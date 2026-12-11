package controller

import (
	"encoding/json"
	"net/http"

	"github.com/irootkernel/haepari/internal/controller/observerprofile"
	"github.com/irootkernel/haepari/internal/identity"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/irootkernel/haepari/internal/platform"
)

type describeAPI struct {
	Base     string `json:"base"`
	Contract string `json:"contract"`
	Digest   string `json:"digest"`
	Envelope string `json:"envelope"`
}

type describeEvent struct {
	Mode      string `json:"mode"`
	Scope     string `json:"scope"`
	Operation string `json:"operation,omitempty"`
	Path      string `json:"path,omitempty"`
}

// describeDocument is aquarium.describe/v1, generated per process from
// in-memory values only.
type describeDocument struct {
	Schema          string          `json:"schema"`
	Tool            string          `json:"tool"`
	ToolVersion     string          `json:"tool_version"`
	InstanceID      string          `json:"instance_id"`
	PeerCheck       string          `json:"peer_check"`
	ProtocolVersion int             `json:"protocol_version"`
	Manifest        string          `json:"manifest"`
	API             []describeAPI   `json:"api"`
	Events          []describeEvent `json:"events"`
	RequiredHeaders []string        `json:"required_headers"`
	Capabilities    []string        `json:"capabilities"`
	ContentOrigins  []string        `json:"content_origins"`
}

// describe serves GET /aquarium/v1/describe bare, without the envelope. It
// reads no durable state: the installation id is held in memory.
func (s *runtimeServer) describe(w http.ResponseWriter, r *http.Request) {
	check := s.peerCheck
	if check == "" {
		check = platform.PeerCheck()
	}
	document := describeDocument{
		Schema: "aquarium.describe/v1", Tool: "haepari", ToolVersion: identity.Version, InstanceID: s.installationID(),
		PeerCheck: check, ProtocolVersion: 1, Manifest: "/aquarium/v1/operations",
		API: []describeAPI{{Base: "/v1", Contract: "json-schema-2020-12", Digest: observerprofile.Digest(observerprofile.Contract), Envelope: "haepari.envelope/v1"}},
		Events: []describeEvent{
			{Mode: "wait", Scope: "tool", Operation: "changes.wait"},
			{Mode: "ndjson", Scope: "resource", Path: "/v1/jobs/{id}/events"},
		},
		RequiredHeaders: []string{"X-Haepari-Protocol-Min", "X-Haepari-Protocol-Max", "X-Haepari-Protocol"},
		Capabilities:    managed.Capabilities(),
		ContentOrigins:  []string{},
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(document)
}

// operations serves the embedded operation manifest byte for byte.
func (s *runtimeServer) operations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(observerprofile.Operations)
}
