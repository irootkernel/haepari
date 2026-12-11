package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/irootkernel/haepari/internal/managed"
)

const (
	clientAuditFile    = "client-audit.jsonl"
	clientAuditRotated = "client-audit.1.jsonl"
	clientAuditSchema  = "haepari.client-audit/v1"
	clientAuditLimit   = 1 << 20
	clientAuditLineCap = 4096
	maxAuditContext    = 4096
)

// clientAuditHeaders are the Aquarium interface set §4.2 client-context
// headers by canonical name, in §4.2 order. Idempotency-Key and unknown
// Aquarium-* names are neither recorded nor a trigger.
var clientAuditHeaders = []string{
	"Aquarium-Client", "Aquarium-Actor", "Aquarium-Actor-Via", "Aquarium-Principal-Ref", "Aquarium-Request-Id",
	"Aquarium-Origin", "Aquarium-Shell-Origin", "Aquarium-Auth-Strength", "Aquarium-Step-Up-At",
	"Aquarium-Passive-Read", "Aquarium-Context",
}

// clientAuditGrammar is the §4.2 value grammar. Aquarium-Context is checked
// separately against the §7.1 reference grammar.
var clientAuditGrammar = map[string]*regexp.Regexp{
	"Aquarium-Client":        regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}/[A-Za-z0-9][A-Za-z0-9.+-]{0,63}$`),
	"Aquarium-Actor":         regexp.MustCompile(`^user$`),
	"Aquarium-Actor-Via":     regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`),
	"Aquarium-Principal-Ref": regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}:[A-Za-z0-9_-]{16,128}$`),
	"Aquarium-Request-Id":    regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`),
	"Aquarium-Origin":        regexp.MustCompile(`^(local|remote)$`),
	"Aquarium-Shell-Origin":  regexp.MustCompile(`^https?://[A-Za-z0-9.-]{1,253}(:[0-9]{1,5})?$`),
	"Aquarium-Auth-Strength": regexp.MustCompile(`^(session|step-up)$`),
	"Aquarium-Step-Up-At":    regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`),
	"Aquarium-Passive-Read":  regexp.MustCompile(`^1$`),
}

// observerReadIDs are the manifest's seven remote reads, where
// Aquarium-Passive-Read is valid on GET and HEAD.
var observerReadIDs = []string{"resources.list", "resource.inspect", "jobs.list", "inspect", "events", "locks.list", "changes.wait"}

// clientAudit appends one bounded JSON line per request that carries a §4.2
// header to a private file under the controller root. It never opens SQLite,
// never calls the ledger and never changes a response; any failure drops the
// line.
type clientAudit struct {
	mu      sync.Mutex
	root    string
	limit   int64 // rotation size; a test seam
	lineCap int
	now     func() time.Time
	dropped atomic.Int64 // test observation only; never exposed
}

func newClientAudit(root string) *clientAudit {
	return &clientAudit{root: root, limit: clientAuditLimit, lineCap: clientAuditLineCap, now: time.Now}
}

// wrap is the outermost handler. A request without a §4.2 header goes to next
// unchanged. Otherwise the operation, method and header values are resolved
// before dispatch, and the line is appended when the first final status is
// written, or as an implicit 200 when the handler returns silently while the
// request is still live. A client that disconnects before any status leaves
// no line.
func (a *clientAudit) wrap(mux *http.ServeMux, table []route, next http.Handler) http.Handler {
	if a == nil {
		return next
	}
	byPattern := make(map[string]route, len(table))
	for _, rt := range table {
		byPattern[rt.pattern] = rt
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		present := false
		for _, name := range clientAuditHeaders {
			if len(r.Header[name]) > 0 {
				present = true
				break
			}
		}
		if !present {
			next.ServeHTTP(w, r)
			return
		}
		operation := auditOperation(mux, byPattern, r)
		method := "invalid"
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodPost:
			method = r.Method
		}
		fields := auditFields(r.Header, method, operation)
		audited := &auditWriter{ResponseWriter: w, emit: func(status int) {
			a.append(a.line(operation, method, status, fields))
		}}
		next.ServeHTTP(audited, r)
		if !audited.emitted && r.Context().Err() == nil {
			audited.record(http.StatusOK)
		}
	})
}

// auditOperation names the matched route with its manifest id, describe or
// operations, the id of an accepted wildcard action, or unknown. A gate
// refusal keeps the route's id because the route is resolved before dispatch.
func auditOperation(mux *http.ServeMux, byPattern map[string]route, r *http.Request) string {
	_, pattern := mux.Handler(r)
	rt, ok := byPattern[pattern]
	if !ok {
		return "unknown"
	}
	if len(rt.actions) == 0 {
		return rt.id
	}
	action := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
	if slices.Contains(rt.actions, action) {
		return rt.id + action
	}
	return "unknown"
}

type auditField struct {
	name  string
	value any // a valid string, "invalid", or the Context summary
}

type auditContext struct {
	Count  int    `json:"count"`
	SHA256 string `json:"sha256"`
}

// auditFields returns the present headers in §4.2 order. A duplicated or
// invalid value is recorded as "invalid"; a valid Context is recorded as its
// count and digest, never as its refs.
func auditFields(header http.Header, method, operation string) []auditField {
	var fields []auditField
	single := func(name string) (string, bool) {
		values := header[name]
		return strings.Join(values, ""), len(values) == 1
	}
	for _, name := range clientAuditHeaders {
		values := header[name]
		if len(values) == 0 {
			continue
		}
		value, once := single(name)
		field := auditField{name: name, value: "invalid"}
		switch {
		case !once:
		case name == "Aquarium-Context":
			if count, ok := auditContextCount(value); ok {
				sum := sha256.Sum256([]byte(value))
				field.value = auditContext{Count: count, SHA256: hex.EncodeToString(sum[:])}
			}
		case !clientAuditGrammar[name].MatchString(value):
		case name == "Aquarium-Step-Up-At":
			if strength, ok := single("Aquarium-Auth-Strength"); ok && strength == "step-up" {
				field.value = value
			}
		case name == "Aquarium-Passive-Read":
			if (method == http.MethodGet || method == http.MethodHead) && slices.Contains(observerReadIDs, operation) {
				field.value = value
			}
		default:
			field.value = value
		}
		fields = append(fields, field)
	}
	return fields
}

// auditContextCount accepts 1-16 §7.1 refs separated by "," with one
// optional following space, at most 4,096 bytes in total. Duplicates are valid.
func auditContextCount(value string) (int, bool) {
	if len(value) == 0 || len(value) > maxAuditContext {
		return 0, false
	}
	parts := strings.Split(value, ",")
	if len(parts) > managed.MaxContextRefs {
		return 0, false
	}
	for i, part := range parts {
		if i > 0 {
			part = strings.TrimPrefix(part, " ")
		}
		if !managed.ValidContextRef(part) {
			return 0, false
		}
	}
	return len(parts), true
}

// line encodes the compact record. Every value is grammar-bounded or replaced
// by "invalid", so the line is at most 1,154 bytes for every input.
func (a *clientAudit) line(operation, method string, status int, fields []auditField) []byte {
	var b strings.Builder
	quote := func(s string) string {
		encoded, _ := json.Marshal(s)
		return string(encoded)
	}
	b.WriteString(`{"schema":"` + clientAuditSchema + `","at":`)
	b.WriteString(quote(a.now().UTC().Format("2006-01-02T15:04:05Z")))
	b.WriteString(`,"operation":` + quote(operation) + `,"method":` + quote(method) + `,"status":` + strconv.Itoa(status))
	for _, field := range fields {
		encoded, err := json.Marshal(field.value)
		if err != nil {
			encoded = []byte(`"invalid"`)
		}
		b.WriteString("," + quote(field.name) + ":" + string(encoded))
	}
	b.WriteString("}\n")
	return []byte(b.String())
}

// append writes one line. It drops the line on any failure: a line above the
// cap; a path that is not a private regular file owned by this user with one
// link; an open, rotation or write error. At most one rotation happens per
// append, and nothing is fsynced.
func (a *clientAudit) append(line []byte) {
	if len(line) > a.lineCap {
		a.dropped.Add(1)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.appendLocked(line) {
		a.dropped.Add(1)
	}
}

func (a *clientAudit) appendLocked(line []byte) bool {
	path := filepath.Join(a.root, clientAuditFile)
	file, size, ok := openClientAudit(path)
	if !ok {
		return false
	}
	if size+int64(len(line)) > a.limit {
		_ = file.Close()
		if size == 0 || os.Rename(path, filepath.Join(a.root, clientAuditRotated)) != nil {
			return false
		}
		if file, size, ok = openClientAudit(path); !ok {
			return false
		}
		if size+int64(len(line)) > a.limit {
			_ = file.Close()
			return false
		}
	}
	n, err := file.Write(line)
	closeErr := file.Close()
	return err == nil && closeErr == nil && n == len(line)
}

// openClientAudit opens without following a link and without blocking on a
// FIFO, then requires a regular file owned by this user, with one link and no
// group or other permission bits.
func openClientAudit(path string) (*os.File, int64, bool) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, 0, false
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, 0, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Uid != uint32(os.Getuid()) || stat.Nlink != 1 || stat.Mode&0077 != 0 {
		_ = file.Close()
		return nil, 0, false
	}
	return file, info.Size(), true
}

// auditWriter records the first final status. Write, Flush and FlushError
// imply 200. FlushError passes the inner flush error through, and Unwrap keeps
// the write deadline of follow streams reachable.
type auditWriter struct {
	http.ResponseWriter
	emitted bool
	emit    func(int)
}

func (w *auditWriter) record(status int) {
	if !w.emitted {
		w.emitted = true
		w.emit(status)
	}
}

func (w *auditWriter) WriteHeader(code int) {
	if code >= 200 {
		w.record(code)
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *auditWriter) Write(b []byte) (int, error) {
	w.record(http.StatusOK)
	return w.ResponseWriter.Write(b)
}

func (w *auditWriter) FlushError() error {
	w.record(http.StatusOK)
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *auditWriter) Flush() { _ = w.FlushError() }

func (w *auditWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
