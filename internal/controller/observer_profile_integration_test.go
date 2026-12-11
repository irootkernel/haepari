//go:build integration

package controller

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/irootkernel/haepari/internal/client"
	"github.com/irootkernel/haepari/internal/controller/observerprofile"
	"github.com/irootkernel/haepari/internal/identity"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/irootkernel/haepari/internal/platform"
	"github.com/irootkernel/haepari/internal/state"
	"github.com/irootkernel/haepari/internal/store/sqlite"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// The manifest types fix the canonical field order of operations.json.
type profileManifest struct {
	Schema     string             `json:"schema"`
	Tool       string             `json:"tool"`
	API        string             `json:"api"`
	Operations []profileOperation `json:"operations"`
	Errors     []profileError     `json:"errors"`
}

type profileOperation struct {
	ID       string   `json:"id"`
	Method   string   `json:"method"`
	Path     string   `json:"path"`
	Class    string   `json:"class"`
	Remote   bool     `json:"remote"`
	Blocking bool     `json:"blocking,omitempty"`
	Effects  []string `json:"effects,omitempty"`
	Body     string   `json:"body"`
	Response string   `json:"response"`
}

type profileError struct {
	Code        string `json:"code"`
	HTTPStatus  int    `json:"http_status"`
	ActionClass string `json:"action_class"`
	Retryable   bool   `json:"retryable"`
}

func decodeProfileManifest() profileManifest {
	ginkgo.GinkgoHelper()
	gomega.Expect(managed.ValidateUniqueJSONKeys(observerprofile.Operations)).To(gomega.Succeed())
	decoder := json.NewDecoder(bytes.NewReader(observerprofile.Operations))
	decoder.DisallowUnknownFields()
	var manifest profileManifest
	gomega.Expect(decoder.Decode(&manifest)).To(gomega.Succeed())
	return manifest
}

// observerSection returns the lines of docs/contracts/observer.md between the
// heading start and the next heading of the same or a higher level.
func observerSection(start string) []string {
	ginkgo.GinkgoHelper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "contracts", "observer.md"))
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	level := strings.Index(start, " ")
	var lines []string
	in := false
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := scanner.Text()
		if line == start {
			in = true
			continue
		}
		if in && strings.HasPrefix(line, "#") && strings.Index(line, " ") <= level {
			break
		}
		if in {
			lines = append(lines, line)
		}
	}
	gomega.Expect(in).To(gomega.BeTrue(), start)
	return lines
}

var profileTicked = regexp.MustCompile("`([^`]*)`")

// observerPins returns the pinned digests by file name.
func observerPins() map[string]string {
	ginkgo.GinkgoHelper()
	pins := map[string]string{}
	for _, line := range observerSection("### Describe, contract and digests") {
		cells := profileTicked.FindAllStringSubmatch(line, -1)
		if len(cells) == 2 && strings.HasSuffix(cells[0][1], ".json") {
			pins[cells[0][1]] = cells[1][1]
		}
	}
	return pins
}

func profileEnvelope(raw []byte) client.Envelope {
	ginkgo.GinkgoHelper()
	var envelope client.Envelope
	gomega.Expect(json.Unmarshal(raw, &envelope)).To(gomega.Succeed(), string(raw))
	return envelope
}

// profileCode returns the status and error code of a reply; 200 replies have
// no code.
func profileCode(reply task049Reply) (int, string) {
	ginkgo.GinkgoHelper()
	envelope := profileEnvelope(reply.raw)
	if envelope.Error == nil {
		return reply.status, ""
	}
	return reply.status, envelope.Error.Code
}

func profilePost(base, path, body string) task049Reply {
	ginkgo.GinkgoHelper()
	request, err := http.NewRequest("POST", base+path, strings.NewReader(body))
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	request.Header.Set("X-Haepari-Protocol", protocol)
	request.Header.Set("X-Haepari-Protocol-Min", "1")
	request.Header.Set("X-Haepari-Protocol-Max", "1")
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer response.Body.Close()
	var raw bytes.Buffer
	_, err = raw.ReadFrom(response.Body)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return task049Reply{status: response.StatusCode, raw: raw.Bytes()}
}

func expectedInstallationID(root string) string {
	sum := sha256.Sum256([]byte(root))
	return "local-" + hex.EncodeToString(sum[:8])
}

// profileFinished submits one Job and cancels it while queued, so it is
// finished with a stored result.
func profileFinished(f *attributionFixture, key string) managed.Receipt {
	ginkgo.GinkgoHelper()
	queued := f.submitAttributed(key, "")
	_, err := f.s.ledger.CancelQueued(queued.JobID, queued.JobRevision, "cancel-"+key)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	done, err := f.s.ledger.Snapshot(queued.JobID)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(done.JobState).To(gomega.Equal("finished"))
	return done
}

// startProfileController runs the controller on root and returns a socket
// client and a stop function that requires a clean nil return.
func startProfileController(root state.Root) (*http.Client, func()) {
	ginkgo.GinkgoHelper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, root) }()
	gomega.Eventually(func() error { _, err := os.Stat(root.SocketPath); return err }, 10*time.Second, 10*time.Millisecond).Should(gomega.Succeed())
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		gomega.Eventually(done, 10*time.Second).Should(gomega.Receive(gomega.BeNil()))
	}
	ginkgo.DeferCleanup(stop)
	return unixHTTPClient(root.SocketPath), stop
}

func socketMarker(c *http.Client) managed.ChangeMarker {
	ginkgo.GinkgoHelper()
	reply := profileGet(c, "/v1/changes/wait?after=none")
	return task049Marker(task049Reply{status: reply.status, raw: reply.raw})
}

var _ = ginkgo.Describe("Task050ObserverProfile", ginkgo.Label("integration"), func() {
	ginkgo.It("keeps the embedded manifest equal to the route table, observer.md and its canonical bytes", func() {
		manifest := decodeProfileManifest()
		encoded, err := json.MarshalIndent(manifest, "", "  ")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(append(encoded, '\n'))).To(gomega.Equal(string(observerprofile.Operations)))
		var root map[string]json.RawMessage
		gomega.Expect(json.Unmarshal(observerprofile.Operations, &root)).To(gomega.Succeed())
		gomega.Expect(root).To(gomega.HaveLen(5))
		gomega.Expect([]string{manifest.Schema, manifest.Tool, manifest.API}).To(gomega.Equal([]string{"aquarium.operation-manifest/v1", "haepari", "/v1"}))

		f := newAttributionFixture()
		table := f.s.routeTable()
		var profile []string
		expected := map[string]string{}
		for _, rt := range table {
			method, path, _ := strings.Cut(rt.pattern, " ")
			if strings.HasPrefix(path, "/aquarium/") {
				profile = append(profile, rt.pattern+" "+rt.id)
				continue
			}
			if len(rt.actions) == 0 {
				expected[method+" "+path] = rt.id
				continue
			}
			for _, action := range rt.actions {
				expected[method+" "+strings.TrimSuffix(path, "{action}")+action] = rt.id + action
			}
		}
		gomega.Expect(profile).To(gomega.ConsistOf("GET /aquarium/v1/describe describe", "GET /aquarium/v1/operations operations"))
		gomega.Expect(table).To(gomega.HaveLen(26))
		actual := map[string]string{}
		ids := map[string]bool{}
		var reads []string
		for _, op := range manifest.Operations {
			pair := op.Method + " " + op.Path
			gomega.Expect(actual).NotTo(gomega.HaveKey(pair))
			gomega.Expect(ids).NotTo(gomega.HaveKey(op.ID))
			actual[pair], ids[op.ID] = op.ID, true
			gomega.Expect(op.Body).To(gomega.Equal(map[string]string{"GET": "none", "POST": "json"}[op.Method]), op.ID)
			gomega.Expect(op.Response).To(gomega.Equal("json"))
			switch op.Class {
			case "read":
				gomega.Expect(op.Remote).To(gomega.BeTrue(), op.ID)
				reads = append(reads, op.ID)
			case "local_only":
				gomega.Expect(op.Remote).To(gomega.BeFalse(), op.ID)
			default:
				ginkgo.Fail("unexpected class " + op.Class)
			}
		}
		gomega.Expect(actual).To(gomega.Equal(expected))
		gomega.Expect(reads).To(gomega.Equal(observerReadIDs))
		var blocking, effects []string
		for _, op := range manifest.Operations {
			if op.Blocking {
				blocking = append(blocking, op.ID)
			}
			if op.Effects != nil {
				effects = append(effects, op.ID+"="+strings.Join(op.Effects, ","))
			}
		}
		gomega.Expect(blocking).To(gomega.Equal([]string{"changes.wait", "wait", "lock.wait"}))
		gomega.Expect(effects).To(gomega.Equal([]string{"doctor=active-probe"}))

		ginkgo.By("observer.md tables list the same entries in the same order")
		var documented []string
		for _, line := range observerSection("### Read subset and manifest") {
			cells := profileTicked.FindAllStringSubmatch(line, -1)
			if len(cells) >= 2 && strings.HasPrefix(line, "| `") && strings.Contains(cells[1][1], " /") {
				entry := cells[0][1] + " " + cells[1][1]
				if strings.Contains(line, "`blocking: true`") {
					entry += " blocking"
				}
				documented = append(documented, entry)
			}
		}
		var manifestRows []string
		for _, op := range manifest.Operations {
			entry := op.ID + " " + op.Method + " " + op.Path
			if op.Blocking {
				entry += " blocking"
			}
			manifestRows = append(manifestRows, entry)
		}
		gomega.Expect(documented).To(gomega.Equal(manifestRows))
		var documentedErrors []profileError
		for _, line := range observerSection("### Error table") {
			cells := strings.Split(strings.Trim(line, "| "), " | ")
			if len(cells) == 5 && strings.HasPrefix(cells[0], "`") {
				var status int
				_, err := fmt.Sscan(cells[1], &status)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				documentedErrors = append(documentedErrors, profileError{Code: strings.Trim(cells[0], "`"), HTTPStatus: status, ActionClass: strings.Trim(cells[2], "`"), Retryable: cells[3] == "true"})
			}
		}
		gomega.Expect(documentedErrors).To(gomega.Equal(manifest.Errors))
	})

	ginkgo.It("answers every manifest entry with envelope operation equal to its id and no row change", func() {
		f := newAttributionFixture()
		manifest := decodeProfileManifest()
		counts := task049RowCounts(f.db)
		for _, op := range manifest.Operations {
			path := strings.ReplaceAll(op.Path, "{id}", "bad!id")
			var reply task049Reply
			switch {
			case op.ID == "lock.wait":
				reply = task049Get(f.server.URL, path+"?timeout=0", false)
			case op.ID == "changes.wait":
				reply = task049Get(f.server.URL, path+"?after=none", false)
			case op.ID == "resource.inspect":
				reply = task049Get(f.server.URL, strings.ReplaceAll(op.Path, "{id}", "missing"), false)
			case op.Method == "GET":
				reply = task049Get(f.server.URL, path, false)
			default:
				reply = profilePost(f.server.URL, path, "x")
			}
			gomega.Expect(reply.elapsed).To(gomega.BeNumerically("<", 5*time.Second), op.ID)
			gomega.Expect(profileEnvelope(reply.raw).Operation).To(gomega.Equal(op.ID), string(reply.raw))
		}
		gomega.Expect(task049RowCounts(f.db)).To(gomega.Equal(counts))
	})

	ginkgo.It("lints the single-file contract and pins both digests (R050B-02, R050B-05)", func() {
		contract := observerprofile.Contract
		gomega.Expect(managed.ValidateUniqueJSONKeys(contract)).To(gomega.Succeed())
		var compact bytes.Buffer
		gomega.Expect(json.Compact(&compact, contract)).To(gomega.Succeed())
		var indented bytes.Buffer
		gomega.Expect(json.Indent(&indented, compact.Bytes(), "", "  ")).To(gomega.Succeed())
		gomega.Expect(string(contract)).To(gomega.Equal(indented.String() + "\n"))
		var document map[string]any
		gomega.Expect(json.Unmarshal(contract, &document)).To(gomega.Succeed())
		var rootKeys []string
		for key := range document {
			rootKeys = append(rootKeys, key)
		}
		gomega.Expect(rootKeys).To(gomega.ConsistOf("$schema", "title", "$comment", "$defs"))
		gomega.Expect(document["$schema"]).To(gomega.Equal("https://json-schema.org/draft/2020-12/schema"))
		defs := document["$defs"].(map[string]any)
		for _, name := range []string{"envelope", "error", "observer_record", "change_marker"} {
			gomega.Expect(defs).To(gomega.HaveKey(name))
		}
		var walk func(any)
		walk = func(node any) {
			switch v := node.(type) {
			case map[string]any:
				gomega.Expect(v).NotTo(gomega.HaveKey("$id"))
				if ref, ok := v["$ref"].(string); ok {
					gomega.Expect(ref).To(gomega.HavePrefix("#/$defs/"))
					gomega.Expect(defs).To(gomega.HaveKey(strings.TrimPrefix(ref, "#/$defs/")))
				}
				for _, child := range v {
					walk(child)
				}
			case []any:
				for _, child := range v {
					walk(child)
				}
			}
		}
		walk(document)
		marker := defs["change_marker"].(map[string]any)
		gomega.Expect(marker["additionalProperties"]).To(gomega.Equal(false))
		gomega.Expect(marker["$comment"]).To(gomega.ContainSubstring("#/$defs/changes_wait_response"))
		for _, read := range observerReadIDs {
			name := strings.ReplaceAll(read, ".", "_")
			gomega.Expect(defs).To(gomega.HaveKey(name + "_response"))
			query := defs[name+"_query"].(map[string]any)
			gomega.Expect(query["additionalProperties"]).To(gomega.Equal(false), name)
		}

		ginkgo.By("Gul's single-file vector and the observer.md pins")
		gomega.Expect(observerprofile.Digest([]byte("{}"))).To(gomega.Equal("sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a"))
		pins := observerPins()
		gomega.Expect(pins).To(gomega.Equal(map[string]string{
			"haepari-observer.schema.json": observerprofile.Digest(observerprofile.Contract),
			"operations.json":              observerprofile.Digest(observerprofile.Operations),
		}))
	})

	ginkgo.It("serves Describe and the manifest bare behind the three-header gate", func() {
		f := newAttributionFixture()
		served := task049Get(f.server.URL, "/aquarium/v1/operations", false)
		gomega.Expect(served.status).To(gomega.Equal(200))
		gomega.Expect(served.raw).To(gomega.Equal(observerprofile.Operations))
		reply := task049Get(f.server.URL, "/aquarium/v1/describe", false)
		gomega.Expect(reply.status).To(gomega.Equal(200))
		want, err := json.Marshal(describeDocument{
			Schema: "aquarium.describe/v1", Tool: "haepari", ToolVersion: identity.Version, InstanceID: f.s.installationID(),
			PeerCheck: platform.PeerCheckUID, ProtocolVersion: 1, Manifest: "/aquarium/v1/operations",
			API:             []describeAPI{{Base: "/v1", Contract: "json-schema-2020-12", Digest: observerprofile.Digest(observerprofile.Contract), Envelope: "haepari.envelope/v1"}},
			Events:          []describeEvent{{Mode: "wait", Scope: "tool", Operation: "changes.wait"}, {Mode: "ndjson", Scope: "resource", Path: "/v1/jobs/{id}/events"}},
			RequiredHeaders: []string{"X-Haepari-Protocol-Min", "X-Haepari-Protocol-Max", "X-Haepari-Protocol"},
			Capabilities:    managed.Capabilities(), ContentOrigins: []string{},
		})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(reply.raw)).To(gomega.Equal(string(want) + "\n"))
		gomega.Expect(string(reply.raw)).To(gomega.ContainSubstring(`"content_origins":[]`))
		var hello struct {
			Data struct {
				Capabilities []string `json:"capabilities"`
			} `json:"data"`
		}
		gomega.Expect(json.Unmarshal(task049Get(f.server.URL, "/v1/hello", false).raw, &hello)).To(gomega.Succeed())
		gomega.Expect(hello.Data.Capabilities).To(gomega.Equal(managed.Capabilities()))
		gomega.Expect(hello.Data.Capabilities).To(gomega.HaveLen(12))
		gomega.Expect(hello.Data.Capabilities[11]).To(gomega.Equal(managed.ObserverProfileCapability))
		for _, path := range []string{"/aquarium/v1/describe", "/aquarium/v1/operations"} {
			for _, missing := range []string{"X-Haepari-Protocol", "X-Haepari-Protocol-Min", "X-Haepari-Protocol-Max"} {
				request, err := http.NewRequest("GET", f.server.URL+path, nil)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				for _, name := range []string{"X-Haepari-Protocol", "X-Haepari-Protocol-Min", "X-Haepari-Protocol-Max"} {
					if name != missing {
						request.Header.Set(name, map[string]string{"X-Haepari-Protocol": protocol}[name]+map[bool]string{true: "1"}[name != "X-Haepari-Protocol"])
					}
				}
				response, err := http.DefaultClient.Do(request)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				var envelope client.Envelope
				gomega.Expect(json.NewDecoder(response.Body).Decode(&envelope)).To(gomega.Succeed())
				_ = response.Body.Close()
				gomega.Expect(response.StatusCode).To(gomega.Equal(400), path+" without "+missing)
				gomega.Expect(envelope.Error.Code).To(gomega.Equal("PROTOCOL_UNSUPPORTED"))
			}
		}
	})

	ginkgo.It("accepts every declared query key and refuses undeclared keys only on the five rejecting reads (EE050-08, r050b B1)", func() {
		f := newAttributionFixture()
		first := f.submitAttributed("query-a", "")
		f.submitAttributed("query-b", "")
		f.acquireAttributed("review", "query-lock-a", "")
		f.acquireAttributed("review", "query-lock-b", "")
		cursor := func(path string) string {
			var page struct {
				Data struct {
					NextCursor string `json:"next_cursor"`
				} `json:"data"`
			}
			reply := task049Get(f.server.URL, path+"?limit=1", false)
			gomega.Expect(json.Unmarshal(reply.raw, &page)).To(gomega.Succeed())
			gomega.Expect(page.Data.NextCursor).NotTo(gomega.BeEmpty(), path)
			return page.Data.NextCursor
		}
		var contract struct {
			Defs map[string]map[string]any `json:"$defs"`
		}
		gomega.Expect(json.Unmarshal(observerprofile.Contract, &contract)).To(gomega.Succeed())
		reads := map[string]struct {
			path   string
			base   string
			values map[string]string
		}{
			"resources.list":   {"/v1/resources", "", map[string]string{"cursor": cursor("/v1/resources"), "limit": "1"}},
			"resource.inspect": {"/v1/resources/local-a", "", map[string]string{}},
			"jobs.list":        {"/v1/jobs", "", map[string]string{"resource": "local-a", "state": "queued", "cursor": cursor("/v1/jobs"), "limit": "1", "active": "1", "attribution": "1"}},
			"inspect":          {"/v1/jobs/" + first.JobID, "", map[string]string{"attribution": "1"}},
			"events":           {"/v1/jobs/" + first.JobID + "/events", "", map[string]string{"after": "0", "limit": "1", "follow": "0"}},
			"locks.list":       {"/v1/locks", "", map[string]string{"lock": "review", "cursor": cursor("/v1/locks"), "limit": "1", "active": "1", "attribution": "1"}},
			"changes.wait":     {"/v1/changes/wait", "after=none&", map[string]string{"after": "none", "timeout": "0s"}},
		}
		gomega.Expect(reads).To(gomega.HaveLen(len(observerReadIDs)))
		for _, id := range observerReadIDs {
			read := reads[id]
			declared := contract.Defs[strings.ReplaceAll(id, ".", "_")+"_query"]["properties"].(map[string]any)
			var keys []string
			for key := range declared {
				keys = append(keys, key)
				value, ok := read.values[key]
				gomega.Expect(ok).To(gomega.BeTrue(), id+" "+key)
				query := read.base + key + "=" + value
				if key == "after" && id == "changes.wait" {
					query = "after=" + value
				}
				reply := task049Get(f.server.URL, read.path+"?"+query, false)
				gomega.Expect(reply.status).To(gomega.Equal(200), id+"?"+query+" "+string(reply.raw))
			}
			sort.Strings(keys)
			var documented []string
			for key := range read.values {
				documented = append(documented, key)
			}
			sort.Strings(documented)
			gomega.Expect(keys).To(gomega.Equal(documented), id)
			reply := task049Get(f.server.URL, read.path+"?"+read.base+"undeclared=1", false)
			status, code := profileCode(reply)
			if id == "inspect" || id == "resource.inspect" {
				gomega.Expect(status).To(gomega.Equal(200), id)
				continue
			}
			gomega.Expect([]any{status, code}).To(gomega.Equal([]any{400, "INVALID_REQUEST"}), id)
		}
	})

	ginkgo.It("proves the error table equal to the implemented mapping (V77)", func() {
		ginkgo.By("static mapping")
		manifest := decodeProfileManifest()
		rows := map[string]profileError{}
		for _, row := range manifest.Errors {
			rows[row.Code] = row
			gomega.Expect(row.Retryable).To(gomega.BeFalse())
		}
		classes := map[string]string{"INVALID_REQUEST": "fix_request", "PROTOCOL_UNSUPPORTED": "incompatible", "NOT_FOUND": "target_missing", "RESULT_UNAVAILABLE": "empty", "RECOVERY_BLOCKED": "operator_repair", "STORAGE_UNAVAILABLE": "unavailable"}
		gomega.Expect(rows).To(gomega.HaveLen(len(classes)))
		for code, class := range classes {
			gomega.Expect(rows[code].ActionClass).To(gomega.Equal(class), code)
		}
		for _, c := range []struct {
			err    error
			code   string
			status int
			retry  string
		}{
			{managed.ErrInvalid, "INVALID_REQUEST", 400, "none"},
			{managed.ErrNotFound, "NOT_FOUND", 404, "none"},
			{managed.ErrResultUnavailable, "RESULT_UNAVAILABLE", 400, "none"},
			{managed.ErrBlocked, "RECOVERY_BLOCKED", 409, "none"},
			{errors.New("unclassified read failure"), "STORAGE_UNAVAILABLE", 503, "reconcile"},
		} {
			recorder := httptest.NewRecorder()
			reject(recorder, "jobs.list", c.err)
			envelope := profileEnvelope(recorder.Body.Bytes())
			gomega.Expect([]any{recorder.Code, envelope.Error.Code, envelope.Error.Retry}).To(gomega.Equal([]any{c.status, c.code, c.retry}))
			gomega.Expect(rows[c.code].HTTPStatus).To(gomega.Equal(c.status), c.code)
		}
		for err, code := range map[error]string{managed.ErrInvalid: "INVALID_REQUEST", managed.ErrResultUnavailable: "RESULT_UNAVAILABLE", managed.ErrNotFound: "NOT_FOUND", errors.New("x"): "STORAGE_UNAVAILABLE"} {
			issue := observerFailure(err)
			gomega.Expect(issue.Code).To(gomega.Equal(code))
			gomega.Expect(issue.Retry).To(gomega.Equal(map[bool]string{true: "reconcile", false: "none"}[code == "STORAGE_UNAVAILABLE"]))
			gomega.Expect(rows).To(gomega.HaveKey(code))
		}

		ginkgo.By("per-read matrix with profile-conformant requests")
		f := newAttributionFixture()
		job := f.submitAttributed("matrix-job", "")
		tombstoned := profileFinished(f, "matrix-tombstone")
		gomega.Expect(f.s.ledger.RetainAdmissionTombstone(tombstoned.JobID)).To(gomega.Succeed())
		purged := profileFinished(f, "matrix-purged")
		history, err := f.s.ledger.EventsAfter(purged.JobID, 0, 1000)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		floor := history.CurrentCursor
		gomega.Expect(f.s.ledger.PurgeEventsThrough(purged.JobID, floor)).To(gomega.Succeed())
		observed := map[string]int{}
		expect := func(path string, status int, code string) {
			ginkgo.GinkgoHelper()
			reply := task049Get(f.server.URL, path, false)
			gotStatus, gotCode := profileCode(reply)
			gomega.Expect([]any{gotStatus, gotCode}).To(gomega.Equal([]any{status, code}), path+" "+string(reply.raw))
			if code != "" {
				observed[code] = status
			}
		}
		expect("/v1/resources", 200, "")
		expect("/v1/resources?limit=0", 400, "INVALID_REQUEST")
		expect("/v1/resources/local-a", 200, "")
		expect("/v1/resources/missing", 404, "NOT_FOUND")
		expect("/v1/jobs", 200, "")
		expect("/v1/jobs?limit=0", 400, "INVALID_REQUEST")
		expect("/v1/jobs/"+job.JobID, 200, "")
		expect("/v1/jobs/missing-job", 404, "NOT_FOUND")
		expect("/v1/jobs/"+job.JobID+"/events", 200, "")
		expect("/v1/jobs/"+job.JobID+"/events?limit=0", 400, "INVALID_REQUEST")
		expect("/v1/jobs/missing-job/events", 404, "NOT_FOUND")
		expect("/v1/jobs/"+tombstoned.JobID+"/events", 400, "RESULT_UNAVAILABLE")
		expect("/v1/locks", 200, "")
		expect("/v1/locks?limit=0", 400, "INVALID_REQUEST")
		expect("/v1/changes/wait?after=none", 200, "")
		expect("/v1/changes/wait?after=bad", 400, "INVALID_REQUEST")
		resync := task049Get(f.server.URL, fmt.Sprintf("/v1/jobs/%s/events?after=%d", purged.JobID, floor), false)
		gomega.Expect(resync.status).To(gomega.Equal(200), string(resync.raw))
		var batch struct {
			Data managed.EventBatch `json:"data"`
		}
		gomega.Expect(json.Unmarshal(resync.raw, &batch)).To(gomega.Succeed())
		gomega.Expect(batch.Data.Resync).NotTo(gomega.BeNil())
		for _, path := range []string{"/v1/resources", "/v1/resources/local-a", "/v1/jobs", "/v1/jobs/" + job.JobID, "/v1/jobs/" + job.JobID + "/events", "/v1/locks", "/v1/changes/wait?after=none", "/aquarium/v1/describe", "/aquarium/v1/operations"} {
			reply := task049Get(f.server.URL, path, true)
			status, code := profileCode(reply)
			gomega.Expect([]any{status, code}).To(gomega.Equal([]any{400, "PROTOCOL_UNSUPPORTED"}), path)
			observed[code] = status
		}
		// STORAGE_UNAVAILABLE comes from the pinned fault below; RECOVERY_BLOCKED
		// stays in the table although only stored-record validation produces it
		// on a remote read (Q5), so the equality excludes exactly that row.
		observed["STORAGE_UNAVAILABLE"] = 503
		var codes []string
		for code, status := range observed {
			codes = append(codes, code)
			gomega.Expect(rows[code].HTTPStatus).To(gomega.Equal(status), code)
		}
		var table []string
		for code := range rows {
			if code != "RECOVERY_BLOCKED" {
				table = append(table, code)
			}
		}
		gomega.Expect(codes).To(gomega.ConsistOf(table))
	})

	ginkgo.It("returns 503 STORAGE_UNAVAILABLE with reconcile for an unreadable stored result after restart (K5-4)", func() {
		f := newAttributionFixture()
		finished := profileFinished(f, "fault-job")
		f.server.Close()
		gomega.Expect(f.db.Close()).To(gomega.Succeed())
		db, err := sqlite.Open(f.root.DBPath)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = db.Exec(`UPDATE managed_jobs SET result_json=CAST('{' AS BLOB) WHERE id=?`, finished.JobID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(db.Close()).To(gomega.Succeed())
		c, stop := startProfileController(f.root)
		for _, path := range []string{"/v1/jobs", "/v1/jobs/" + finished.JobID} {
			reply := profileGet(c, path)
			envelope := profileEnvelope(reply.raw)
			gomega.Expect([]any{reply.status, envelope.Error.Code, envelope.Error.Retry}).To(gomega.Equal([]any{503, "STORAGE_UNAVAILABLE", "reconcile"}), path)
		}
		gomega.Expect(profileGet(c, "/aquarium/v1/describe").status).To(gomega.Equal(200))
		gomega.Expect(profileGet(c, "/v1/changes/wait?after=none").status).To(gomega.Equal(200))
		events := profileGet(c, "/v1/jobs/"+finished.JobID+"/events")
		fmt.Fprintf(ginkgo.GinkgoWriter, "events for the corrupted Job (recorded, not asserted): %d %s", events.status, events.raw)
		stop()
	})

	ginkgo.It("keeps installation_id across restart and a wipe at the same path, with a new epoch", func() {
		root := peerRoot()
		c, stop := startProfileController(root)
		describeID := func() string {
			var describe describeDocument
			gomega.Expect(json.Unmarshal(profileGet(c, "/aquarium/v1/describe").raw, &describe)).To(gomega.Succeed())
			var hello struct {
				Data struct {
					InstallationID string `json:"installation_id"`
				} `json:"data"`
			}
			gomega.Expect(json.Unmarshal(profileGet(c, "/v1/hello").raw, &hello)).To(gomega.Succeed())
			var locks struct {
				Data struct {
					InstallationID string `json:"installation_id"`
				} `json:"data"`
			}
			gomega.Expect(json.Unmarshal(profileGet(c, "/v1/locks").raw, &locks)).To(gomega.Succeed())
			gomega.Expect(describe.InstanceID).To(gomega.Equal(hello.Data.InstallationID))
			gomega.Expect(describe.InstanceID).To(gomega.Equal(locks.Data.InstallationID))
			return describe.InstanceID
		}
		id := describeID()
		gomega.Expect(id).To(gomega.MatchRegexp(`^local-[0-9a-f]{16}$`))
		gomega.Expect(id).To(gomega.Equal(expectedInstallationID(root.Path)))
		epoch := socketMarker(c).Epoch
		stop()
		c, stop = startProfileController(root)
		gomega.Expect(describeID()).To(gomega.Equal(id))
		restarted := socketMarker(c).Epoch
		gomega.Expect(restarted).NotTo(gomega.Equal(epoch))
		stop()
		gomega.Expect(os.RemoveAll(root.Path)).To(gomega.Succeed())
		c, stop = startProfileController(root)
		gomega.Expect(describeID()).To(gomega.Equal(id))
		gomega.Expect(socketMarker(c).Epoch).NotTo(gomega.BeElementOf(epoch, restarted))
		stop()
	})

	ginkgo.It("bootstraps from the registered values and the documents alone over a 103-byte socket path", func() {
		parent, err := os.MkdirTemp("/private/tmp", "hp-boot-")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		ginkgo.DeferCleanup(os.RemoveAll, parent)
		path := filepath.Join(parent, strings.Repeat("r", 90-len(parent)-1))
		gomega.Expect(path).To(gomega.HaveLen(90))
		root, err := state.Resolve(path)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(root.SocketPath).To(gomega.HaveLen(103))
		_, stop := startProfileController(root)
		pins := observerPins()

		ginkgo.By("1-2: connect to <realpath(root)>/control.sock and check the peer UID")
		real, err := filepath.EvalSymlinks(path)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		socket := filepath.Join(real, "control.sock")
		conn, err := net.Dial("unix", socket)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		uid, err := platform.PeerCredentialReader()(conn)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(uid).To(gomega.Equal(uint32(os.Getuid())))
		gomega.Expect(conn.Close()).To(gomega.Succeed())
		c := unixHTTPClient(socket)

		ginkgo.By("3: Describe against the pinned instance, protocol and contract digest")
		var describe describeDocument
		gomega.Expect(json.Unmarshal(profileGet(c, "/aquarium/v1/describe").raw, &describe)).To(gomega.Succeed())
		gomega.Expect(describe.InstanceID).To(gomega.Equal(expectedInstallationID(real)))
		gomega.Expect(describe.ProtocolVersion).To(gomega.Equal(1))
		gomega.Expect(describe.API[0].Digest).To(gomega.Equal(pins["haepari-observer.schema.json"]))

		ginkgo.By("4: the manifest from Describe's path, against its pin")
		served := profileGet(c, describe.Manifest)
		gomega.Expect(observerprofile.Digest(served.raw)).To(gomega.Equal(pins["operations.json"]))
		var manifest profileManifest
		gomega.Expect(json.Unmarshal(served.raw, &manifest)).To(gomega.Succeed())
		paths := map[string]string{}
		for _, op := range manifest.Operations {
			paths[op.ID] = op.Path
		}

		ginkgo.By("5-6: the baseline marker, then the snapshot reads")
		gomega.Expect(describe.Events[0].Operation).To(gomega.Equal("changes.wait"))
		baseline := socketMarker(c)
		for _, read := range []string{"resources.list", "jobs.list", "locks.list"} {
			gomega.Expect(profileGet(c, paths[read]).status).To(gomega.Equal(200), read)
		}

		ginkgo.By("7: the wait loop returns on a commit by a second client")
		go func() {
			defer ginkgo.GinkgoRecover()
			time.Sleep(100 * time.Millisecond)
			request, err := http.NewRequest("POST", "http://localhost/v1/resources", strings.NewReader(`{"spec":{"schema":"haepari.resource/v1","id":"boot-lock","kind":"lock"}}`))
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			request.Header.Set("X-Haepari-Protocol", protocol)
			request.Header.Set("X-Haepari-Protocol-Min", "1")
			request.Header.Set("X-Haepari-Protocol-Max", "1")
			response, err := unixHTTPClient(socket).Do(request)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			_ = response.Body.Close()
			gomega.Expect(response.StatusCode).To(gomega.Equal(200))
		}()
		start := time.Now()
		reply := profileGet(c, paths["changes.wait"]+"?after="+baseline.String()+"&timeout=25s")
		gomega.Expect(time.Since(start)).To(gomega.BeNumerically("<", time.Second))
		next := task049Marker(task049Reply{status: reply.status, raw: reply.raw})
		gomega.Expect(next.Epoch).To(gomega.Equal(baseline.Epoch))
		gomega.Expect(next.Generation).To(gomega.BeNumerically(">", baseline.Generation))
		stop()
	})
})
