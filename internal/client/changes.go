package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/irootkernel/haepari/internal/managed"
)

// changesWaitGrace bounds the wait request beyond its server timeout. Hello is
// not covered, as for every other command.
var changesWaitGrace = 5 * time.Second

// ErrInvalidChangeMarker reports a well-formed reply whose marker data is
// invalid. It does not wrap managed.ErrInvalid, so the CLI exits 6.
var ErrInvalidChangeMarker = errors.New("controller returned an invalid change marker")

var changeGenerationPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// WaitChanges blocks until the controller-wide change marker differs from
// after, or timeout elapses, and returns the current marker. A nil after asks
// for the current marker at once. It needs controller-observation/v1.
func (c *Client) WaitChanges(ctx context.Context, after *managed.ChangeMarker, timeout time.Duration) (managed.ChangeMarker, Envelope, error) {
	if err := c.requireCapability(managed.ControllerObservationCapability); err != nil {
		return managed.ChangeMarker{}, Envelope{}, err
	}
	if timeout < 0 || timeout > managed.MaxChangesWait || after != nil && !managed.ValidChangeEpoch(after.Epoch) {
		return managed.ChangeMarker{}, Envelope{}, managed.ErrInvalid
	}
	value := "none"
	if after != nil {
		value = after.String()
	}
	query := url.Values{"after": {value}, "timeout": {timeout.String()}}.Encode()
	ctx, cancel := context.WithTimeout(ctx, timeout+changesWaitGrace)
	defer cancel()
	envelope, err := c.call(ctx, "GET", "/v1/changes/wait?"+query, nil, nil)
	if err != nil {
		return managed.ChangeMarker{}, envelope, err
	}
	marker, ok := decodeChangeMarker(envelope)
	if !ok || after != nil && marker.Epoch == after.Epoch && marker.Generation < after.Generation {
		return managed.ChangeMarker{}, Envelope{}, ErrInvalidChangeMarker
	}
	return marker, envelope, nil
}

// decodeChangeMarker accepts exactly {"epoch":<32 lowercase hex>,
// "generation":<canonical uint64>} with no duplicate or extra key.
func decodeChangeMarker(envelope Envelope) (managed.ChangeMarker, bool) {
	if envelope.Operation != "changes.wait" || managed.ValidateUniqueJSONKeys(envelope.Data) != nil {
		return managed.ChangeMarker{}, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(envelope.Data, &fields) != nil || len(fields) != 2 {
		return managed.ChangeMarker{}, false
	}
	rawEpoch, okEpoch := fields["epoch"]
	rawGeneration, okGeneration := fields["generation"]
	if !okEpoch || !okGeneration {
		return managed.ChangeMarker{}, false
	}
	var epoch string
	if !bytes.HasPrefix(bytes.TrimSpace(rawEpoch), []byte(`"`)) || json.Unmarshal(rawEpoch, &epoch) != nil || !managed.ValidChangeEpoch(epoch) {
		return managed.ChangeMarker{}, false
	}
	digits := string(bytes.TrimSpace(rawGeneration))
	if !changeGenerationPattern.MatchString(digits) {
		return managed.ChangeMarker{}, false
	}
	generation, err := strconv.ParseUint(digits, 10, 64)
	if err != nil {
		return managed.ChangeMarker{}, false
	}
	return managed.ChangeMarker{Epoch: epoch, Generation: generation}, true
}
