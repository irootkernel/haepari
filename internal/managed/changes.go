package managed

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strconv"
	"time"
)

// ControllerObservationCapability advertises the controller-wide change marker.
const ControllerObservationCapability = "controller-observation/v1"

const (
	// DefaultChangesWait is the change-marker wait used when timeout is absent.
	DefaultChangesWait = 25 * time.Second
	// MaxChangesWait bounds one change-marker wait.
	MaxChangesWait = 60 * time.Second
)

var (
	changeEpochPattern  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	changesAfterPattern = regexp.MustCompile(`^([0-9a-f]{32}):(0|[1-9][0-9]{0,19})$`)
)

// ChangeMarker is the controller-wide change marker: a random per-process
// epoch and the number of counted commits in that process. It is a wake-up
// signal only and carries no data, history, progress or authority.
type ChangeMarker struct {
	Epoch      string `json:"epoch"`
	Generation uint64 `json:"generation"`
}

// String returns the marker in the after grammar, epoch:generation.
func (m ChangeMarker) String() string {
	return m.Epoch + ":" + strconv.FormatUint(m.Generation, 10)
}

// ValidChangeEpoch reports whether s is 32 lowercase hexadecimal digits.
func ValidChangeEpoch(s string) bool { return changeEpochPattern.MatchString(s) }

// ParseChangesAfter parses the after value: none, or epoch:generation with a
// canonical decimal generation of at most 2^64-1.
func ParseChangesAfter(s string) (ChangeMarker, bool, error) {
	if s == "none" {
		return ChangeMarker{}, true, nil
	}
	parts := changesAfterPattern.FindStringSubmatch(s)
	if parts == nil {
		return ChangeMarker{}, false, ErrInvalid
	}
	generation, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil {
		return ChangeMarker{}, false, ErrInvalid
	}
	return ChangeMarker{Epoch: parts[1], Generation: generation}, false, nil
}

func newChangeEpoch() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// ChangeMarker returns the current marker together with the broadcast channel
// of the same generation, read atomically. The channel closes on the next
// broadcasting commit, whether or not that commit advances the marker.
func (l *Ledger) ChangeMarker() (ChangeMarker, <-chan struct{}) {
	l.changesMu.Lock()
	defer l.changesMu.Unlock()
	if l.changes == nil {
		l.changes = make(chan struct{})
	}
	return ChangeMarker{Epoch: l.epoch, Generation: l.generation}, l.changes
}
