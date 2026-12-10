package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/irootkernel/haepari/internal/managed"
	"github.com/irootkernel/haepari/internal/state"
)

const protocol = "managed-execution/v1"
const maxResponseBytes = managed.MaxEnvelopeBytes

var ErrParentContext = errors.New("invalid inherited parent context")

type Client struct {
	http             *http.Client
	minimum, maximum int
	Hello            Handshake
}
type Handshake struct {
	Protocol       string   `json:"protocol"`
	Version        int      `json:"protocol_version"`
	InstallationID string   `json:"installation_id"`
	Capabilities   []string `json:"capabilities"`
}
type Envelope struct {
	Schema    string          `json:"schema"`
	Operation string          `json:"operation"`
	OK        bool            `json:"ok"`
	Data      json.RawMessage `json:"data,omitempty"`
	Error     *Issue          `json:"error,omitempty"`
}
type Issue struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Retry   string `json:"retry"`
}

func (i *Issue) Error() string { return i.Code }

func Connect(ctx context.Context, root state.Root) (*Client, error) {
	return ConnectRange(ctx, root, 1, 1)
}
func ConnectRange(ctx context.Context, root state.Root, minimum, maximum int) (*Client, error) {
	if minimum < 1 || maximum < minimum {
		return nil, managed.ErrInvalid
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", root.SocketPath)
	}}
	c := &Client{http: &http.Client{Transport: transport}, minimum: minimum, maximum: maximum}
	var hello Handshake
	if _, err := c.call(ctx, "GET", "/v1/hello", nil, &hello); err != nil {
		c.Close()
		return nil, err
	}
	if hello.Protocol != protocol || hello.InstallationID == "" || hello.Version != 1 || hello.Version < minimum || hello.Version > maximum || !slices.Contains(hello.Capabilities, protocol) {
		c.Close()
		return nil, &Issue{Code: "PROTOCOL_UNSUPPORTED", Message: "Invalid protocol negotiation response.", Retry: "none"}
	}
	c.Hello = hello
	return c, nil
}
func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) newRequest(ctx context.Context, method, path string, input any) (*http.Request, error) {
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://haepari"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Haepari-Protocol", protocol)
	minimum, maximum := c.minimum, c.maximum
	if minimum == 0 && maximum == 0 {
		minimum, maximum = 1, 1
	}
	req.Header.Set("X-Haepari-Protocol-Min", strconv.Itoa(minimum))
	req.Header.Set("X-Haepari-Protocol-Max", strconv.Itoa(maximum))
	if raw := os.Getenv(managed.ParentContextEnvironment); raw != "" {
		if _, err := managed.DecodeParentChain(raw); err != nil {
			return nil, fmt.Errorf("%s: %w: %w", managed.ParentContextEnvironment, ErrParentContext, managed.ErrInvalid)
		}
		req.Header.Set(managed.ParentContextHeader, raw)
	}
	if raw := os.Getenv(managed.LockGrantEnvironment); raw != "" {
		if _, err := managed.DecodeLockGrant(raw); err != nil {
			return nil, fmt.Errorf("%s: %w: %w", managed.LockGrantEnvironment, ErrLockGrantContext, managed.ErrInvalid)
		}
		req.Header.Set(managed.LockGrantHeader, raw)
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}
func (c *Client) call(ctx context.Context, method, path string, input any, target any) (Envelope, error) {
	req, err := c.newRequest(ctx, method, path, input)
	if err != nil {
		return Envelope{}, err
	}
	response, err := c.http.Do(req)
	if err != nil {
		return Envelope{}, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return Envelope{}, err
	}
	if len(raw) > maxResponseBytes {
		return Envelope{}, errors.New("oversized controller response")
	}
	if _, err := managed.DecodeEnvelope(raw); err != nil {
		return Envelope{}, err
	}
	var envelope Envelope
	if err = json.Unmarshal(raw, &envelope); err != nil {
		return Envelope{}, err
	}
	if !envelope.OK {
		if envelope.Error == nil {
			return Envelope{}, errors.New("controller error without code")
		}
		return envelope, envelope.Error
	}
	if target != nil {
		if err := json.Unmarshal(envelope.Data, target); err != nil {
			return Envelope{}, err
		}
	}
	return envelope, nil
}
func (c *Client) Register(ctx context.Context, spec []byte) (Envelope, error) {
	if resource, err := managed.DecodeResource(spec); err == nil && resource.Kind == "lock" {
		if err := c.requireAdvisoryLock(); err != nil {
			return Envelope{}, err
		}
	}
	return c.call(ctx, "POST", "/v1/resources", map[string]any{"spec": json.RawMessage(spec)}, nil)
}
func (c *Client) Submit(ctx context.Context, spec []byte, key string) (managed.Receipt, Envelope, error) {
	return c.SubmitWithContextRefs(ctx, spec, key, nil)
}

// SubmitWithContextRefs adds refs only when present and advertised; without
// refs the body bytes equal Submit's.
func (c *Client) SubmitWithContextRefs(ctx context.Context, spec []byte, key string, refs []string) (managed.Receipt, Envelope, error) {
	var receipt managed.Receipt
	body := map[string]any{"spec": json.RawMessage(spec), "request_key": key}
	if len(refs) > 0 {
		if err := c.requireCapability(managed.ContextRefsCapability); err != nil {
			return receipt, Envelope{}, err
		}
		body["context_refs"] = refs
	}
	envelope, err := c.call(ctx, "POST", "/v1/jobs", body, &receipt)
	return receipt, envelope, err
}

type Inspection struct {
	Receipt       managed.Receipt                   `json:"receipt"`
	Result        *managed.Result                   `json:"result,omitempty"`
	QueueBlocker  *managed.QueueBlocker             `json:"queue_blocker,omitempty"`
	Supplementary []managed.EvidenceRecoveryOutcome `json:"supplementary,omitempty"`
}

func (c *Client) Inspect(ctx context.Context, id string) (Inspection, Envelope, error) {
	var data Inspection
	envelope, err := c.call(ctx, "GET", "/v1/jobs/"+url.PathEscape(id), nil, &data)
	return data, envelope, err
}

// AttributedInspection is the observer-reads/v1 opt-in inspect body.
type AttributedInspection struct {
	Inspection
	Suite       string   `json:"suite,omitempty"`
	ContextRefs []string `json:"context_refs,omitempty"`
}

// InspectAttributed requires observer-reads/v1 and sends no request without it.
func (c *Client) InspectAttributed(ctx context.Context, id string) (AttributedInspection, Envelope, error) {
	var data AttributedInspection
	if err := c.requireCapability(managed.ObserverReadsCapability); err != nil {
		return data, Envelope{}, err
	}
	envelope, err := c.call(ctx, "GET", "/v1/jobs/"+url.PathEscape(id)+"?attribution=1", nil, &data)
	return data, envelope, err
}
func (c *Client) Wait(ctx context.Context, id string, timeout time.Duration) (managed.Result, Envelope, error) {
	var result managed.Result
	if timeout <= 0 {
		return result, Envelope{}, fmt.Errorf("invalid wait timeout")
	}
	envelope, err := c.call(ctx, "GET", "/v1/jobs/"+url.PathEscape(id)+"/wait?timeout="+url.QueryEscape(timeout.String()), nil, &result)
	return result, envelope, err
}

func (c *Client) SetAvailability(ctx context.Context, q managed.AvailabilityRequest, resume bool) (managed.ResourceStatus, Envelope, error) {
	action := "pause"
	if resume {
		action = "resume"
	}
	var result managed.ResourceStatus
	envelope, err := c.call(ctx, "POST", "/v1/resources/"+url.PathEscape(q.ResourceID)+"/"+action, q, &result)
	return result, envelope, err
}

func (c *Client) InspectResource(ctx context.Context, id string) (managed.ResourceStatus, Envelope, error) {
	var result managed.ResourceStatus
	envelope, err := c.call(ctx, "GET", "/v1/resources/"+url.PathEscape(id), nil, &result)
	return result, envelope, err
}

func (c *Client) CompleteManual(ctx context.Context, jobID string, result json.RawMessage, revision int64) (managed.Receipt, Envelope, error) {
	var receipt managed.Receipt
	input := struct {
		Result           json.RawMessage `json:"result"`
		ExpectedRevision int64           `json:"expected_revision"`
	}{result, revision}
	envelope, err := c.call(ctx, "POST", "/v1/jobs/"+url.PathEscape(jobID)+"/manual/complete", input, &receipt)
	return receipt, envelope, err
}
