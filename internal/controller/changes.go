package controller

import (
	"net/http"
	"net/url"
	"time"

	"github.com/irootkernel/haepari/internal/managed"
)

// changesQuery parses the closed changes.wait query: after is required and
// timeout is optional, each at most once, and no other key is accepted.
func changesQuery(raw string) (managed.ChangeMarker, bool, time.Duration, error) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return managed.ChangeMarker{}, false, 0, managed.ErrInvalid
	}
	for key, values := range q {
		if key != "after" && key != "timeout" || len(values) != 1 {
			return managed.ChangeMarker{}, false, 0, managed.ErrInvalid
		}
	}
	values, ok := q["after"]
	if !ok {
		return managed.ChangeMarker{}, false, 0, managed.ErrInvalid
	}
	after, none, err := managed.ParseChangesAfter(values[0])
	if err != nil {
		return managed.ChangeMarker{}, false, 0, managed.ErrInvalid
	}
	timeout := managed.DefaultChangesWait
	if values, ok := q["timeout"]; ok {
		timeout, err = time.ParseDuration(values[0])
		if err != nil || timeout < 0 || timeout > managed.MaxChangesWait {
			return managed.ChangeMarker{}, false, 0, managed.ErrInvalid
		}
	}
	return after, none, timeout, nil
}

// changesWait serves the controller-wide change marker. It never opens a
// database transaction: it reads the marker and the broadcast channel
// atomically and waits on the channel, one fixed deadline or the request. A
// broadcast that does not advance the marker is absorbed and the deadline is
// kept. It reads no parent-context or lock-grant header.
func (s *runtimeServer) changesWait(w http.ResponseWriter, r *http.Request) {
	after, none, timeout, err := changesQuery(r.URL.RawQuery)
	if err != nil {
		reject(w, "changes.wait", managed.ErrInvalid)
		return
	}
	var deadline <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		deadline = timer.C
	}
	for {
		current, changed := s.ledger.ChangeMarker()
		if s.beforeChangesWait != nil {
			s.beforeChangesWait()
		}
		switch {
		case none, current.Epoch != after.Epoch, current.Generation > after.Generation:
			send(w, http.StatusOK, "changes.wait", current, nil)
			return
		case current.Generation < after.Generation:
			reject(w, "changes.wait", managed.ErrInvalid)
			return
		case timeout == 0:
			send(w, http.StatusOK, "changes.wait", current, nil)
			return
		}
		select {
		case <-changed:
		case <-deadline:
			current, _ = s.ledger.ChangeMarker()
			send(w, http.StatusOK, "changes.wait", current, nil)
			return
		case <-r.Context().Done():
			return
		}
	}
}
