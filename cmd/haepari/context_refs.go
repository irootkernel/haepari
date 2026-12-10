package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/irootkernel/haepari/internal/client"
	"github.com/irootkernel/haepari/internal/managed"
)

// ambientContextVariable is read only by this short-lived CLI. The controller,
// runner and workloads never read it, and no ref is passed to a workload.
const ambientContextVariable = "AQUARIUM_CONTEXT"

const maxAmbientContextBytes = 4096

// contextRefFlag collects every --context-ref occurrence in order.
type contextRefFlag []string

func (f *contextRefFlag) String() string { return strings.Join(*f, ",") }
func (f *contextRefFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

// explicitContextRefs checks the occurrence count and grammar before any
// connection. Errors name only the position, never the value.
func explicitContextRefs(values []string) ([]string, error) {
	if len(values) > managed.MaxContextRefs {
		return nil, fmt.Errorf("--context-ref accepts at most %d occurrences", managed.MaxContextRefs)
	}
	var refs []string
	seen := map[string]bool{}
	for i, value := range values {
		if !managed.ValidContextRef(value) {
			return nil, fmt.Errorf("--context-ref %d is not a valid context reference (aq:<kind>:<namespace>:<value>, at most %d bytes)", i+1, managed.MaxContextRefBytes)
		}
		if !seen[value] {
			seen[value] = true
			refs = append(refs, value)
		}
	}
	return refs, nil
}

type ambientContext struct {
	refs    []string
	ignored string
	invalid int
}

// readAmbientContext applies the whole-value rules first; any failure ignores
// the entire value. Bad elements are then dropped one by one.
func readAmbientContext(lookup func(string) (string, bool)) ambientContext {
	raw, ok := lookup(ambientContextVariable)
	if !ok {
		return ambientContext{}
	}
	if raw == "" {
		return ambientContext{ignored: "empty value"}
	}
	if len(raw) > maxAmbientContextBytes {
		return ambientContext{ignored: fmt.Sprintf("over %d bytes", maxAmbientContextBytes)}
	}
	if !utf8.ValidString(raw) {
		return ambientContext{ignored: "invalid UTF-8"}
	}
	if managed.ValidateUniqueJSONKeys([]byte(raw)) != nil {
		return ambientContext{ignored: "invalid JSON"}
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	var value json.RawMessage
	if decoder.Decode(&value) != nil {
		return ambientContext{ignored: "invalid JSON"}
	}
	var tail json.RawMessage
	if decoder.Decode(&tail) != io.EOF {
		return ambientContext{ignored: "invalid JSON"}
	}
	value = bytes.TrimSpace(value)
	var object map[string]json.RawMessage
	if len(value) == 0 || value[0] != '{' || json.Unmarshal(value, &object) != nil || object == nil {
		return ambientContext{ignored: "not a JSON object"}
	}
	if version, ok := object["v"]; !ok || !bytes.Equal(bytes.TrimSpace(version), []byte("1")) {
		return ambientContext{ignored: "v is not 1"}
	}
	list, ok := object["refs"]
	list = bytes.TrimSpace(list)
	if !ok || len(list) == 0 || list[0] != '[' {
		return ambientContext{ignored: "refs is not an array"}
	}
	var items []json.RawMessage
	if json.Unmarshal(list, &items) != nil {
		return ambientContext{ignored: "refs is not an array"}
	}
	var result ambientContext
	for _, item := range items {
		item = bytes.TrimSpace(item)
		var ref string
		if len(item) == 0 || item[0] != '"' || json.Unmarshal(item, &ref) != nil || !managed.ValidContextRef(ref) {
			result.invalid++
			continue
		}
		result.refs = append(result.refs, ref)
	}
	return result
}

// mergeContextRefs puts explicit refs first, then ambient refs. A duplicate is
// skipped without counting; each unique ambient ref beyond slot 16 counts once.
func mergeContextRefs(explicit, ambient []string) ([]string, int) {
	var merged []string
	overflow := 0
	seen := map[string]bool{}
	for _, ref := range explicit {
		if !seen[ref] {
			seen[ref] = true
			merged = append(merged, ref)
		}
	}
	for _, ref := range ambient {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		if len(merged) >= managed.MaxContextRefs {
			overflow++
			continue
		}
		merged = append(merged, ref)
	}
	return merged, overflow
}

// gateExplicitContextRefs refuses explicit refs right after hello when the
// controller lacks attribution/v1. It writes nothing about ambient context.
func gateExplicitContextRefs(c *client.Client, explicit []string, stderr io.Writer) int {
	if len(explicit) > 0 && !c.Supports(managed.ContextRefsCapability) {
		return capabilityRefusal(stderr, managed.ContextRefsCapability)
	}
	return 0
}

// sendContextRefs is the single emission point, called immediately before the
// create request. It writes at most one stderr line and never echoes a value.
func sendContextRefs(c *client.Client, explicit []string, ambient ambientContext, stderr io.Writer) []string {
	merged, overflow := mergeContextRefs(explicit, ambient.refs)
	omitted := !c.Supports(managed.ContextRefsCapability) && len(merged) > 0
	if omitted {
		merged = nil
	}
	if line := ambientDiagnostic(ambient, overflow, omitted); line != "" {
		fmt.Fprintln(stderr, line)
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

func ambientDiagnostic(ambient ambientContext, overflow int, omitted bool) string {
	if ambient.ignored != "" {
		return "haepari: " + ambientContextVariable + " ignored (" + ambient.ignored + ")"
	}
	var clauses []string
	if ambient.invalid > 0 {
		clauses = append(clauses, countRefs(ambient.invalid, "invalid ref")+" dropped")
	}
	if overflow > 0 {
		clauses = append(clauses, fmt.Sprintf("%s beyond %d dropped", countRefs(overflow, "ref"), managed.MaxContextRefs))
	}
	if omitted {
		clauses = append(clauses, "refs not sent: controller lacks "+managed.ContextRefsCapability)
	}
	if len(clauses) == 0 {
		return ""
	}
	return "haepari: " + ambientContextVariable + ": " + strings.Join(clauses, "; ")
}

func countRefs(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
