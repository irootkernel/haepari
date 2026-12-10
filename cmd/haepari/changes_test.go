package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"github.com/irootkernel/haepari/internal/client"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

const changesTestEpoch = "0123456789abcdef0123456789abcdef"

// changesController is a fake controller that records every request and
// answers changes.wait with reply.
type changesController struct {
	capabilities []string
	reply        func(http.ResponseWriter)
	mu           sync.Mutex
	requests     []string
}

func (f *changesController) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.URL.Path+"?"+r.URL.RawQuery)
	f.mu.Unlock()
	if r.URL.Path == "/v1/hello" {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schema": "haepari.envelope/v1", "operation": "hello", "ok": true,
			"data": client.Handshake{Protocol: "managed-execution/v1", Version: 1, InstallationID: "fixture", Capabilities: f.capabilities},
		})
		return
	}
	f.reply(w)
}

func (f *changesController) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func changesBody(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func changesCLI(capabilities []string, reply func(http.ResponseWriter)) (*changesController, func()) {
	f := &changesController{capabilities: capabilities, reply: reply}
	_, cleanup := diagnosticCLI(f.serve)
	return f, cleanup
}

func observing() []string {
	return append(append([]string(nil), v011Capabilities...), managed.ContextRefsCapability, managed.ObserverReadsCapability, managed.ControllerObservationCapability)
}

var _ = ginkgo.Describe("Task049ChangesCommand", ginkgo.Label("unit"), func() {
	ginkgo.It("rejects every usage error before connecting", func() {
		f, cleanup := changesCLI(observing(), changesBody(500, ""))
		defer cleanup()
		for _, args := range [][]string{
			{"changes"},
			{"changes", "list", "--json"},
			{"changes", "wait", "extra", "--json"},
			{"changes", "wait", "--bogus", "--json"},
			{"changes", "wait"},
			{"changes", "wait", "--after", "bad", "--json"},
			{"changes", "wait", "--after", strings.ToUpper(changesTestEpoch) + ":1", "--json"},
			{"changes", "wait", "--after", changesTestEpoch + ":01", "--json"},
			{"changes", "wait", "--timeout", "-1s", "--json"},
			{"changes", "wait", "--timeout", "61s", "--json"},
			{"changes", "wait", "--timeout", "abc", "--json"},
		} {
			var stdout, stderr bytes.Buffer
			gomega.Expect(run(args, &stdout, &stderr)).To(gomega.Equal(2), strings.Join(args, " "))
			gomega.Expect(stdout.String()).To(gomega.BeEmpty(), strings.Join(args, " "))
			gomega.Expect(stderr.String()).To(gomega.Equal(changesUsage+"\n"), strings.Join(args, " "))
		}
		gomega.Expect(f.seen()).To(gomega.BeEmpty())
	})

	ginkgo.It("refuses a controller without controller-observation/v1 after hello only", func() {
		for _, capabilities := range [][]string{v011Capabilities, append(append([]string(nil), v011Capabilities...), managed.ContextRefsCapability, managed.ObserverReadsCapability)} {
			f, cleanup := changesCLI(capabilities, changesBody(500, ""))
			var stdout, stderr bytes.Buffer
			gomega.Expect(run([]string{"changes", "wait", "--json"}, &stdout, &stderr)).To(gomega.Equal(2))
			gomega.Expect(stdout.String()).To(gomega.BeEmpty())
			gomega.Expect(stderr.String()).To(gomega.Equal("UNSUPPORTED: The selected controller did not advertise controller-observation/v1.\n"))
			gomega.Expect(f.seen()).To(gomega.Equal([]string{"/v1/hello?"}))
			cleanup()
		}
	})

	ginkgo.It("prints the reply envelope and sends the exact query", func() {
		reply := `{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":true,"data":{"epoch":"` + changesTestEpoch + `","generation":3}}`
		f, cleanup := changesCLI(observing(), changesBody(200, reply+"\n"))
		defer cleanup()
		var stdout, stderr bytes.Buffer
		gomega.Expect(run([]string{"changes", "wait", "--json"}, &stdout, &stderr)).To(gomega.Equal(0))
		gomega.Expect(stdout.String()).To(gomega.Equal(reply + "\n"))
		gomega.Expect(stderr.String()).To(gomega.BeEmpty())
		stdout.Reset()
		gomega.Expect(run([]string{"changes", "wait", "--after", changesTestEpoch + ":3", "--timeout", "0", "--json"}, &stdout, &stderr)).To(gomega.Equal(0))
		gomega.Expect(stdout.String()).To(gomega.Equal(reply + "\n"))
		gomega.Expect(run([]string{"changes", "wait", "--after=none", "--timeout=60s", "--json"}, &stdout, &stderr)).To(gomega.Equal(0))
		gomega.Expect(f.seen()).To(gomega.Equal([]string{
			"/v1/hello?", "/v1/changes/wait?after=none&timeout=25s",
			"/v1/hello?", "/v1/changes/wait?after=" + changesTestEpoch + "%3A3&timeout=0s",
			"/v1/hello?", "/v1/changes/wait?after=none&timeout=1m0s",
		}))
	})

	ginkgo.It("maps refusals, storage loss, a dropped connection and invalid marker data", func() {
		invalid := `{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":false,"error":{"code":"INVALID_REQUEST","message":"The request is malformed or unsafe.","retry":"none"}}`
		storage := `{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":false,"error":{"code":"STORAGE_UNAVAILABLE","message":"Durable state is unavailable; reconcile before retrying.","retry":"reconcile"}}`
		dropped := func(w http.ResponseWriter) {
			conn, _, err := w.(http.Hijacker).Hijack()
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			_ = conn.Close()
		}
		for _, c := range []struct {
			label   string
			reply   func(http.ResponseWriter)
			code    int
			stdout  string
			message string
		}{
			{"refusal", changesBody(400, invalid+"\n"), 2, invalid + "\n", ""},
			{"storage", changesBody(503, storage+"\n"), 6, storage + "\n", ""},
			{"dropped", dropped, 6, "", "EOF"},
			{"invalid data", changesBody(200, `{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":true,"data":{"epoch":"`+changesTestEpoch+`","generation":"3"}}`+"\n"), 6, "", "controller returned an invalid change marker"},
			{"regression", changesBody(200, `{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":true,"data":{"epoch":"`+changesTestEpoch+`","generation":2}}`+"\n"), 6, "", "controller returned an invalid change marker"},
		} {
			_, cleanup := changesCLI(observing(), c.reply)
			var stdout, stderr bytes.Buffer
			gomega.Expect(run([]string{"changes", "wait", "--after", changesTestEpoch + ":3", "--timeout", "1s", "--json"}, &stdout, &stderr)).To(gomega.Equal(c.code), c.label)
			gomega.Expect(stdout.String()).To(gomega.Equal(c.stdout), c.label)
			if c.message == "" {
				gomega.Expect(stderr.String()).To(gomega.BeEmpty(), c.label)
			} else {
				gomega.Expect(stderr.String()).To(gomega.ContainSubstring(c.message), c.label)
			}
			cleanup()
		}
	})
})
