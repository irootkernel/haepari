package managed

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// allowlistHelpers are the six functions whose event kind is an identifier.
// docs/contracts/observer.md names them with their 16 kinds.
var allowlistHelpers = map[string][]string{
	"AdvanceLocal":           {"cleaning", "collecting", "ready", "settling"},
	"RecordLocalPhase":       {"phase_intent", "phase_observed"},
	"RecordVMPrepared":       {"vm_prepared", "vm_retained"},
	"recordVMTransportFact":  {"vm_transport_admission", "vm_transport_binding"},
	"RecordVMSSHMeasurement": {"vm_ssh_exchange_complete", "vm_ssh_exchange_start"},
	"retentionEvent":         {"evidence_recovery_intent", "evidence_recovery_observed", "purge_completed", "purge_intent"},
}

// allowlistDeniedKeys are handle-carrying keys that no allowlisted path may
// contain in any segment. Matching ignores case and underscores.
var allowlistDeniedKeys = []string{"grant_id", "request_id", "request_key", "mutation_key", "MutationKey", "plan_token", "page_token",
	"identity", "Identity", "nonce", "Nonce", "run_id", "boot_id", "controller_owner", "argv", "environment", "workspace",
	"scenario_document", "object", "mac_address"}

// allowlistDeniedSuffixes are the pattern rules over normalized segments:
// *_uuid, *root, path/paths/*_paths, *reference(s) and *_boot.
var allowlistDeniedSuffixes = []string{"uuid", "root", "path", "paths", "reference", "references", "boot"}

type opaquePayload struct{ producer string }

func normalizeAllowlistKey(key string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSuffix(key, "[]"), "_", ""))
}

// deniedAllowlistSegment returns the first segment of path that names a handle.
func deniedAllowlistSegment(path string) (string, bool) {
	for _, segment := range strings.Split(path, ".") {
		key := normalizeAllowlistKey(segment)
		for _, denied := range allowlistDeniedKeys {
			if key == normalizeAllowlistKey(denied) {
				return segment, true
			}
		}
		for _, suffix := range allowlistDeniedSuffixes {
			if (suffix == "path" && key == "path") || (suffix != "path" && strings.HasSuffix(key, suffix)) {
				return segment, true
			}
		}
	}
	return "", false
}

func allowlistViolations(allowed map[string][]string) []string {
	var violations []string
	for kind, paths := range allowed {
		for _, path := range paths {
			if segment, denied := deniedAllowlistSegment(path); denied {
				violations = append(violations, kind+": "+path+" ("+segment+")")
			}
		}
	}
	sort.Strings(violations)
	return violations
}

// readEventAllowlist parses the per-kind table of observer.md and expands
// a.{b,c} and a[].{b,c} entries.
func readEventAllowlist() map[string][]string {
	ginkgo.GinkgoHelper()
	file, err := os.Open(filepath.Join("..", "..", "docs", "contracts", "observer.md"))
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer file.Close()
	ticked := regexp.MustCompile("`([^`]+)`")
	braces := regexp.MustCompile(`^(.*)\{([^}]*)\}$`)
	allowed := map[string][]string{}
	in := false
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "| Kind | Allowed payload fields |" {
			in = true
			continue
		}
		if !in {
			continue
		}
		if !strings.HasPrefix(line, "|") {
			break
		}
		cells := strings.Split(strings.Trim(line, "|"), " | ")
		if strings.HasPrefix(strings.TrimSpace(cells[0]), "---") {
			continue
		}
		gomega.Expect(cells).To(gomega.HaveLen(2), line)
		var paths []string
		for _, match := range ticked.FindAllStringSubmatch(cells[1], -1) {
			if parts := braces.FindStringSubmatch(match[1]); parts != nil {
				for _, leaf := range strings.Split(parts[2], ",") {
					paths = append(paths, parts[1]+leaf)
				}
				continue
			}
			paths = append(paths, match[1])
		}
		if strings.TrimSpace(cells[1]) != "none" {
			gomega.Expect(paths).NotTo(gomega.BeEmpty(), line)
		}
		for _, match := range ticked.FindAllStringSubmatch(cells[0], -1) {
			gomega.Expect(allowed).NotTo(gomega.HaveKey(match[1]), line)
			allowed[match[1]] = paths
		}
	}
	gomega.Expect(scanner.Err()).NotTo(gomega.HaveOccurred())
	gomega.Expect(in).To(gomega.BeTrue(), "observer.md allowlist table")
	return allowed
}

type allowlistSource struct {
	fset  *token.FileSet
	funcs map[string]*ast.FuncDecl
	files []*ast.File
}

func parseAllowlistSource() allowlistSource {
	ginkgo.GinkgoHelper()
	names, err := filepath.Glob("*.go")
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	src := allowlistSource{fset: token.NewFileSet(), funcs: map[string]*ast.FuncDecl{}}
	duplicates := map[string]bool{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(src.fset, name, nil, parser.SkipObjectResolution)
		gomega.Expect(err).NotTo(gomega.HaveOccurred(), name)
		src.files = append(src.files, file)
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				if _, seen := src.funcs[fn.Name.Name]; seen {
					duplicates[fn.Name.Name] = true
				}
				src.funcs[fn.Name.Name] = fn
			}
		}
	}
	for name := range duplicates {
		delete(src.funcs, name)
	}
	return src
}

func (s allowlistSource) text(n ast.Node) string {
	var b bytes.Buffer
	gomega.Expect(printer.Fprint(&b, s.fset, n)).To(gomega.Succeed())
	return strings.Join(strings.Fields(b.String()), " ")
}

func (s allowlistSource) at(n ast.Node) string {
	p := s.fset.Position(n.Pos())
	return p.Filename + ":" + strconv.Itoa(p.Line)
}

// enclosing returns the name of the function declaration that contains n.
func (s allowlistSource) enclosing(n ast.Node) string {
	for name, fn := range s.funcs {
		if fn.Pos() <= n.Pos() && n.End() <= fn.End() {
			return name
		}
	}
	return ""
}

func paramIndex(fn *ast.FuncDecl, name string) int {
	index := 0
	for _, field := range fn.Type.Params.List {
		for _, ident := range field.Names {
			if ident.Name == name {
				return index
			}
			index++
		}
	}
	return -1
}

// callSites returns every call of the named function or method in the package.
func (s allowlistSource) callSites(name string) []*ast.CallExpr {
	var calls []*ast.CallExpr
	for _, file := range s.files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				if fun.Name == name {
					calls = append(calls, call)
				}
			case *ast.SelectorExpr:
				if fun.Sel.Name == name {
					calls = append(calls, call)
				}
			}
			return true
		})
	}
	return calls
}

func stringLiteral(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}

// resolveKindIdent collects the string literals assigned to or compared with
// an identifier kind inside helper, and, for a parameter, the literal
// arguments at the helper's call sites.
func (s allowlistSource) resolveKindIdent(helper, name string) []string {
	fn := s.funcs[helper]
	found := map[string]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range node.Lhs {
				if ident, ok := lhs.(*ast.Ident); ok && ident.Name == name && i < len(node.Rhs) {
					if value, ok := stringLiteral(node.Rhs[i]); ok {
						found[value] = true
					}
				}
			}
		case *ast.BinaryExpr:
			if node.Op == token.EQL {
				for _, pair := range [][2]ast.Expr{{node.X, node.Y}, {node.Y, node.X}} {
					if ident, ok := pair[0].(*ast.Ident); ok && ident.Name == name {
						if value, ok := stringLiteral(pair[1]); ok {
							found[value] = true
						}
					}
				}
			}
		}
		return true
	})
	if index := paramIndex(fn, name); index >= 0 {
		for _, call := range s.callSites(helper) {
			if value, ok := stringLiteral(call.Args[index]); ok {
				found[value] = true
			}
		}
	}
	var kinds []string
	for kind := range found {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return kinds
}

var (
	allowlistTimeType = reflect.TypeFor[time.Time]()
	allowlistRawType  = reflect.TypeFor[json.RawMessage]()
)

// fillAllowlistSample sets every exported field to a non-zero value, so that
// omitempty fields marshal too. json.RawMessage fields become a JSON string.
func fillAllowlistSample(v reflect.Value, depth int) {
	if depth > 8 || !v.CanSet() {
		return
	}
	switch {
	case v.Type() == allowlistTimeType:
		v.Set(reflect.ValueOf(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)))
		return
	case v.Type() == allowlistRawType:
		if len(v.Bytes()) == 0 {
			v.SetBytes([]byte(`"x"`))
		}
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillAllowlistSample(v.Elem(), depth+1)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				fillAllowlistSample(v.Field(i), depth+1)
			}
		}
	case reflect.Slice:
		slice := reflect.MakeSlice(v.Type(), 1, 1)
		fillAllowlistSample(slice.Index(0), depth+1)
		v.Set(slice)
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			fillAllowlistSample(v.Index(i), depth+1)
		}
	case reflect.Map:
		if v.Type().Key().Kind() == reflect.String {
			m := reflect.MakeMap(v.Type())
			value := reflect.New(v.Type().Elem()).Elem()
			fillAllowlistSample(value, depth+1)
			m.SetMapIndex(reflect.ValueOf("key").Convert(v.Type().Key()), value)
			v.Set(m)
		}
	case reflect.Interface:
		if v.IsNil() {
			v.Set(reflect.ValueOf("x"))
		}
	}
}

func joinAllowlistPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

// flattenAllowlistJSON records each path with its JSON kind. An array of
// objects continues under path[].
func flattenAllowlistJSON(prefix string, value any, out map[string]string) {
	switch v := value.(type) {
	case map[string]any:
		if prefix != "" {
			out[prefix] = "object"
		}
		for key, item := range v {
			flattenAllowlistJSON(joinAllowlistPath(prefix, key), item, out)
		}
	case []any:
		out[prefix] = "array of scalars"
		for _, item := range v {
			switch item.(type) {
			case map[string]any, []any:
				out[prefix] = "array of objects"
				flattenAllowlistJSON(prefix+"[]", item, out)
			}
		}
	case string:
		out[prefix] = "string"
	case bool:
		out[prefix] = "bool"
	case float64:
		out[prefix] = "number"
	case nil:
		out[prefix] = "null"
	}
}

type allowlistInstance struct {
	at    string
	kinds []string
	paths map[string]string
}

var _ = ginkgo.Describe("Task050EventAllowlist", ginkgo.Label("unit"), func() {
	ginkgo.It("keeps the observer.md kind table, field paths and handle denylist equal to the emitting code (r046b-C01, PD-01)", func() {
		src := parseAllowlistSource()
		allowed := readEventAllowlist()

		// The vm_not_started details are produced by one marshal site; resolve
		// the raw field from it.
		var details []byte
		for _, file := range src.files {
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				if _, isMap := lit.Type.(*ast.MapType); !isMap {
					return true
				}
				object := map[string]string{}
				for _, element := range lit.Elts {
					kv := element.(*ast.KeyValueExpr)
					key, _ := stringLiteral(kv.Key)
					object[key] = "x"
					if value, _ := stringLiteral(kv.Value); key == "schema" && value == "haepari.vm-not-started/v1" {
						object["schema"] = value
					}
				}
				if object["schema"] == "haepari.vm-not-started/v1" {
					gomega.Expect(details).To(gomega.BeNil(), "one vm_not_started producer")
					var err error
					details, err = json.Marshal(object)
					gomega.Expect(err).NotTo(gomega.HaveOccurred())
				}
				return true
			})
		}
		gomega.Expect(details).NotTo(gomega.BeNil())

		// Every non-literal payload expression, keyed by its enclosing
		// function and source text, maps to a value of its type, or to an
		// opaque payload produced outside this package. Unmapped expressions fail.
		samples := map[string]any{
			"Cancel|current.JobState": "", "Cancel|next": "", "Cancel|before": false, "Cancel|deferred": false,
			"RecordLocalOutcome|outcome":            LocalOutcome{},
			"recordPreparationStop|q.Reason":        "",
			"recordPreparationStop|outcome":         LocalOutcome{},
			"recordPreparationStop|q.NoOwnedEffect": false,
			"recordPreparationStop|q.Identity":      LocalIdentity{},
			"CompleteLocalRun|q":                    LocalTerminationRequest{},
			"recordDiagnosticCause|payload": struct {
				Schema string `json:"schema"`
				Cause  string `json:"cause"`
			}{},
			"BeginEvidenceRecovery|q.MutationKey": "", "BeginEvidenceRecovery|q.Action": "", "BeginEvidenceRecovery|j.ResultDigest": "",
			"BeginEvidenceRecovery|q.AuthorityReference": "",
			"RecordEvidenceRecovery|q.MutationKey":       "", "RecordEvidenceRecovery|o.Stage": "", "RecordEvidenceRecovery|r.Complete": false,
			"RecordEvidenceRecovery|RecoveryDigest(r)": "",
			"PurgeEventsThrough|through":               int64(0),
			"AdmitWithContextRefs|job.ResourceID":      "", "AdmitWithContextRefs|digest": "",
			"Reserve|slot": 0, "Reserve|generation": int64(0), "Reserve|time.Now().UTC().Format(time.RFC3339Nano)": "",
			"recordNoEffectObservationTx|q.Proof.ObservationReference": "", "recordNoEffectObservationTx|q.EvidenceDigest": "",
			"classifyNoEffectTx|q.FailureKind": "", "classifyNoEffectTx|q.VMUnavailable": false, "classifyNoEffectTx|q.HostPauseReason": "",
			"classifyNoEffectTx|availabilityRev": int64(0),
			"settleNoEffectTx|verdict":           Verdict(""),
			"finishQueued|verdict":               Verdict(""), "finishQueued|reason": "",
			"restoreLiveAvailabilityTx|current.ID": "", "restoreLiveAvailabilityTx|proof.QuarantineRevision": int64(0),
			"restoreLiveAvailabilityTx|proof.PriorResource.Reason": "",
			"AdvanceLocal|from":                          "",
			"StartLocal|runID":                           "",
			"ReconcileLocalFailure|LiveReconciliation{}": LiveReconciliation{},
			"SettleLocal|result.FinalVerdict":            Verdict(""), "SettleLocal|result.CleanupOutcome": CleanupOutcome(""),
			"MarkInterrupted|priorState": "", "MarkInterrupted|resource": ResourceStatus{},
			"ClaimManualLocal|q": struct {
				Identity     LocalIdentity
				Revision     int64
				Deadline     time.Time
				Installation string
			}{},
			"RecordManualPreparation|out": LocalOutcome{}, "RecordManualPreparation|workspace": "", "RecordManualPreparation|m.Backend": "",
			"CompleteManual|result":     ManualResult{},
			"ManualDeadline|reason":     "",
			"AbortManual|reason":        "",
			"RecordLocalPhase|p":        LocalPhase{},
			"claimPowerEffect|identity": PowerTransitionIdentity{}, "claimPowerEffect|effect": "",
			"RecordPowerCommandReturn|identity": PowerTransitionIdentity{}, "RecordPowerCommandReturn|effect": "",
			"RecordPowerCommandReturn|success": false, "RecordPowerCommandReturn|digest": "",
			"ConfirmPower|q.Identity": PowerTransitionIdentity{}, "ConfirmPower|state": "", "ConfirmPower|stage": "",
			"ConfirmPower|q.EvidenceDigest": "",
			"RecordPowerRefusal|id":         PowerTransitionIdentity{}, "RecordPowerRefusal|digest": "",
			"DrainHistoricalPower|item.identity": PowerTransitionIdentity{}, "DrainHistoricalPower|stage": "",
			"ResolvePowerCessation|q":                       PowerCessation{},
			"BeginJobRecovery|q":                            JobRecoveryRequest{},
			"BeginJobRecovery|s.PriorResource.Availability": "", "BeginJobRecovery|s.PriorResource.Reason": "",
			"RecordRecoveryClockDiscontinuity|q": struct {
				Identity       LocalIdentity `json:"identity"`
				SnapshotDigest string        `json:"snapshot_digest"`
				ObservedAt     time.Time     `json:"observed_at"`
			}{},
			"ResolveLocalPhase|q":           PhaseResolutionRequest{},
			"BeginPurge|q.ExpectedRevision": int64(0), "BeginPurge|q.SnapshotDigest": "",
			"CompletePurge|q.ExpectedRevision":   int64(0),
			"RecordRunnerReceipt|identity.RunID": "", "RecordRunnerReceipt|kind": "", "RecordRunnerReceipt|digest": "",
			"RecordQueueBlocker|blocker":            QueueBlocker{Reason: "x", Details: details},
			"BeginResourceRecovery|q":               ResourceRecoveryIntent{},
			"CompleteResourceRecovery|availability": "", "CompleteResourceRecovery|reason": "", "CompleteResourceRecovery|q": ResourceRecoveryIntent{},
			"SetAvailability|availability": "", "SetAvailability|reason": "", "SetAvailability|q.ReadinessDigest": "",
			"SetAvailability|q.ObservationReference": "",
			"quarantineResourceTx|reason":            "",
			"HoldManualCapacity|q.LeaseGeneration":   int64(0), "HoldManualCapacity|q.EnvironmentDigest": "",
			"HoldManualCapacity|q.ReadinessDigest": "", "HoldManualCapacity|q.ObservationReference": "",
			"HoldManualCapacity|job.Manual.ScenarioDocument": "", "HoldManualCapacity|job.Manual.RequiredScenarios": []string{},
			"HoldManualCapacity|deadline.Format(time.RFC3339Nano)": "",
			"ClaimVMRun|plan":            opaquePayload{"internal/controller VM plan; allowlist none"},
			"RecordVMPrepared|payload":   opaquePayload{"internal/controller prepared VM record; allowlist none"},
			"recordVMTransportFact|raw":  opaquePayload{"internal/controller transport record; allowlist none"},
			"RecordVMSSHMeasurement|raw": VMSSHExchange{},
			"StartVM|id.RunID":           "",
			"VMRetirementDeadline|prior": struct {
				Identity LocalIdentity `json:"identity"`
				Deadline time.Time     `json:"deadline"`
			}{},
			"BindLocalWorkspace|binding": LocalWorkspaceBinding{},
		}
		used := map[string]bool{}
		sample := func(fn string, e ast.Expr, prefix string, out map[string]string) {
			key := fn + "|" + src.text(e)
			if lit, ok := e.(*ast.CompositeLit); ok {
				key = fn + "|" + src.text(lit.Type) + "{}"
			}
			value, ok := samples[key]
			gomega.Expect(ok).To(gomega.BeTrue(), "unmapped event payload expression %q at %s", key, src.at(e))
			used[key] = true
			if _, opaque := value.(opaquePayload); opaque {
				return
			}
			filled := reflect.New(reflect.TypeOf(value)).Elem()
			filled.Set(reflect.ValueOf(value))
			fillAllowlistSample(filled, 0)
			raw, err := json.Marshal(filled.Interface())
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), key)
			var decoded any
			gomega.Expect(json.Unmarshal(raw, &decoded)).To(gomega.Succeed(), key)
			flattenAllowlistJSON(prefix, decoded, out)
		}
		var literal func(fn string, lit *ast.CompositeLit, prefix string, out map[string]string)
		literal = func(fn string, lit *ast.CompositeLit, prefix string, out map[string]string) {
			if prefix != "" {
				out[prefix] = "object"
			}
			for _, element := range lit.Elts {
				kv := element.(*ast.KeyValueExpr)
				key, ok := stringLiteral(kv.Key)
				gomega.Expect(ok).To(gomega.BeTrue(), "non-literal payload key at %s", src.at(kv))
				path := joinAllowlistPath(prefix, key)
				switch value := kv.Value.(type) {
				case *ast.BasicLit:
					out[path] = map[token.Token]string{token.STRING: "string", token.INT: "number", token.FLOAT: "number"}[value.Kind]
				case *ast.Ident:
					switch value.Name {
					case "true", "false":
						out[path] = "bool"
					case "nil":
						out[path] = "null"
					default:
						sample(fn, value, path, out)
					}
				case *ast.BinaryExpr:
					if slices.Contains([]token.Token{token.EQL, token.NEQ, token.LSS, token.GTR, token.LEQ, token.GEQ, token.LAND, token.LOR}, value.Op) {
						out[path] = "bool"
					} else {
						sample(fn, value, path, out)
					}
				case *ast.CompositeLit:
					if _, isMap := value.Type.(*ast.MapType); isMap {
						literal(fn, value, path, out)
					} else {
						sample(fn, value, path, out)
					}
				default:
					sample(fn, value, path, out)
				}
			}
		}
		payloadPaths := func(fn string, e ast.Expr) map[string]string {
			out := map[string]string{}
			if lit, ok := e.(*ast.CompositeLit); ok {
				if _, isMap := lit.Type.(*ast.MapType); isMap {
					literal(fn, lit, "", out)
					return out
				}
			}
			sample(fn, e, "", out)
			return out
		}

		var instances []allowlistInstance
		resolved := map[string][]string{}
		for _, call := range src.callSites("addEvent") {
			if _, plain := call.Fun.(*ast.Ident); !plain || len(call.Args) != 4 {
				continue
			}
			fn := src.enclosing(call)
			gomega.Expect(fn).NotTo(gomega.BeEmpty(), "addEvent outside a unique function at %s", src.at(call))
			if fn == "addEvent" {
				continue
			}
			var kinds []string
			kindParam := -1
			if value, ok := stringLiteral(call.Args[2]); ok {
				kinds = []string{value}
			} else {
				ident, ok := call.Args[2].(*ast.Ident)
				_, helper := allowlistHelpers[fn]
				gomega.Expect(ok && helper).To(gomega.BeTrue(), "unclassified dynamic event kind at %s", src.at(call))
				kinds = src.resolveKindIdent(fn, ident.Name)
				gomega.Expect(kinds).NotTo(gomega.BeEmpty(), "unresolved event kind at %s", src.at(call))
				resolved[fn] = kinds
				kindParam = paramIndex(src.funcs[fn], ident.Name)
			}
			if payload, isIdent := call.Args[3].(*ast.Ident); isIdent && samples[fn+"|"+payload.Name] == nil {
				if index := paramIndex(src.funcs[fn], payload.Name); index >= 0 {
					// An unmapped parameter payload: resolve each producing call site.
					sites := src.callSites(fn)
					gomega.Expect(sites).NotTo(gomega.BeEmpty(), "no producer of %s payload at %s", fn, src.at(call))
					for _, site := range sites {
						siteKinds := kinds
						if kindParam >= 0 {
							value, ok := stringLiteral(site.Args[kindParam])
							gomega.Expect(ok).To(gomega.BeTrue(), "non-literal kind argument at %s", src.at(site))
							siteKinds = []string{value}
						}
						instances = append(instances, allowlistInstance{at: src.at(site), kinds: siteKinds, paths: payloadPaths(src.enclosing(site), site.Args[index])})
					}
					continue
				}
			}
			instances = append(instances, allowlistInstance{at: src.at(call), kinds: kinds, paths: payloadPaths(fn, call.Args[3])})
		}
		for key := range samples {
			gomega.Expect(used).To(gomega.HaveKey(key), "stale allowlist sample %q", key)
		}

		ginkgo.By("kind coverage: the six helpers and every literal kind equal the observer.md table")
		gomega.Expect(resolved).To(gomega.Equal(allowlistHelpers))
		emitted := map[string]map[string]string{}
		for _, instance := range instances {
			for _, kind := range instance.kinds {
				if emitted[kind] == nil {
					emitted[kind] = map[string]string{}
				}
				for path, kind2 := range instance.paths {
					emitted[kind][path] = kind2
				}
			}
		}
		var missingFromTable, missingFromCode []string
		for kind := range emitted {
			if _, ok := allowed[kind]; !ok {
				missingFromTable = append(missingFromTable, kind)
			}
		}
		for kind := range allowed {
			if _, ok := emitted[kind]; !ok {
				missingFromCode = append(missingFromCode, kind)
			}
		}
		gomega.Expect(missingFromTable).To(gomega.BeEmpty(), "emitted kinds missing from observer.md")
		gomega.Expect(missingFromCode).To(gomega.BeEmpty(), "observer.md kinds that no code emits")
		gomega.Expect(allowed).To(gomega.HaveLen(54))
		helperKinds := 0
		for _, kinds := range allowlistHelpers {
			helperKinds += len(kinds)
		}
		gomega.Expect(helperKinds).To(gomega.Equal(16))

		ginkgo.By("field paths: every allowlisted path is emitted for its kind and is a scalar or an array of scalars")
		for kind, paths := range allowed {
			for _, path := range paths {
				found := false
				for _, instance := range instances {
					if !slices.Contains(instance.kinds, kind) {
						continue
					}
					shape, ok := instance.paths[path]
					if !ok {
						continue
					}
					found = true
					gomega.Expect([]string{"string", "number", "bool", "null", "array of scalars"}).To(gomega.ContainElement(shape), "%s: %s is %s at %s", kind, path, shape, instance.at)
				}
				gomega.Expect(found).To(gomega.BeTrue(), "%s: allowlisted %s is never emitted", kind, path)
			}
		}

		ginkgo.By("handle denylist: no segment of an allowlisted path names a handle (PD-01)")
		gomega.Expect(allowlistViolations(allowed)).To(gomega.BeEmpty())
		gomega.Expect(allowlistViolations(map[string][]string{
			"power_observed":     {"identity.RunID"},
			"termination_proven": {"Identity.JobID"},
		})).To(gomega.Equal([]string{"power_observed: identity.RunID (identity)", "termination_proven: Identity.JobID (Identity)"}))
		for _, control := range []string{"RunID", "run_id", "MutationKey", "mutation_key", "evidence_references", "Workspace_Root", "observed_boot", "object_paths", "utm_vm_uuid", "path"} {
			_, denied := deniedAllowlistSegment("x." + control)
			gomega.Expect(denied).To(gomega.BeTrue(), control)
		}

		ginkgo.By("non-vacuity: every pattern rule and the named keys match keys the code emits")
		keys := map[string]bool{}
		for _, instance := range instances {
			for path := range instance.paths {
				for _, segment := range strings.Split(path, ".") {
					keys[strings.TrimSuffix(segment, "[]")] = true
				}
			}
		}
		for _, suffix := range allowlistDeniedSuffixes {
			matched := false
			for key := range keys {
				normalized := normalizeAllowlistKey(key)
				if (suffix == "path" && normalized == "path") || (suffix != "path" && strings.HasSuffix(normalized, suffix)) {
					matched = true
				}
			}
			if suffix == "paths" {
				// Retained paths and object_paths live in the stored purge
				// intent, not in the purge_intent payload; the rule is contract-only.
				fmt.Fprintf(ginkgo.GinkgoWriter, "contract-only denylist rule paths/*_paths matches an emitted key: %t\n", matched)
				continue
			}
			gomega.Expect(matched).To(gomega.BeTrue(), "denylist rule *%s matches no emitted key", suffix)
		}
		for _, key := range []string{"workspace", "reference", "observation_reference", "identity", "root"} {
			gomega.Expect(keys).To(gomega.HaveKey(key))
		}
		gomega.Expect(emitted["evidence_recovery_intent"]).To(gomega.HaveKey("mutation_key"))
		gomega.Expect(allowed["evidence_recovery_intent"]).To(gomega.Equal([]string{"action"}))
		var contractOnly []string
		for _, denied := range allowlistDeniedKeys {
			found := false
			for key := range keys {
				if normalizeAllowlistKey(key) == normalizeAllowlistKey(denied) {
					found = true
				}
			}
			if !found {
				contractOnly = append(contractOnly, denied)
			}
		}
		fmt.Fprintf(ginkgo.GinkgoWriter, "contract-only denylist keys (no event payload emits them): %s\n", strings.Join(contractOnly, ", "))
	})
})
