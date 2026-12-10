package managed

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
)

// Context references are optional attribution beside Job submissions and lock
// acquisitions. They are stored outside every identity digest, written only in
// the creating transaction and never read for admission, scheduling, locks,
// authorization or replay.
const (
	ContextRefsCapability = "attribution/v1"
	MaxContextRefs        = 16
	MaxContextRefBytes    = 256
)

var contextRefPattern = regexp.MustCompile(`^aq:[a-z][a-z0-9]{0,31}:[a-z][a-z0-9-]{0,31}:[A-Za-z0-9][A-Za-z0-9._-]{0,186}$`)

// ValidContextRef applies the shared opaque reference grammar.
func ValidContextRef(s string) bool {
	return len(s) <= MaxContextRefBytes && contextRefPattern.MatchString(s)
}

// ValidateContextRefs accepts nil as absent. A present list holds 1-16
// distinct valid references.
func ValidateContextRefs(refs []string) error {
	if refs == nil {
		return nil
	}
	if len(refs) == 0 || len(refs) > MaxContextRefs {
		return ErrInvalid
	}
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if !ValidContextRef(ref) || seen[ref] {
			return ErrInvalid
		}
		seen[ref] = true
	}
	return nil
}

// DecodeContextRefs keeps an absent field distinct from null and []: only an
// absent field is nil, and null or an empty array is invalid.
func DecodeContextRefs(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, ErrInvalid
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, ErrInvalid
	}
	if len(items) == 0 || len(items) > MaxContextRefs {
		return nil, ErrInvalid
	}
	refs := make([]string, 0, len(items))
	for _, item := range items {
		item = bytes.TrimSpace(item)
		if len(item) == 0 || item[0] != '"' {
			return nil, ErrInvalid
		}
		var ref string
		if err := json.Unmarshal(item, &ref); err != nil {
			return nil, ErrInvalid
		}
		refs = append(refs, ref)
	}
	if err := ValidateContextRefs(refs); err != nil {
		return nil, err
	}
	return refs, nil
}

func checkContextRefsSchemaTx(tx *sql.Tx) error {
	if _, err := tx.Exec(`SELECT owner_kind,owner_id,refs_json FROM managed_context_refs LIMIT 0`); err != nil {
		return fmt.Errorf("managed schema14 managed_context_refs: %w", err)
	}
	var identity string
	if err := tx.QueryRow(`SELECT identity FROM schema_migrations WHERE version=14`).Scan(&identity); err != nil || identity != "context-refs-v14" {
		return fmt.Errorf("managed schema14 managed_context_refs identity: %v", err)
	}
	return nil
}

func ensureContextRefsIndexesTx(tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE INDEX IF NOT EXISTS managed_jobs_unfinished ON managed_jobs(id) WHERE state != 'finished'`,
		`CREATE INDEX IF NOT EXISTS managed_lock_requests_active ON managed_lock_requests(sequence) WHERE state IN ('queued','granted')`,
	} {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}

// initContextRefsTx adds schema 14 without inventing references: the new table
// starts empty and every schema-13 row is kept as it was.
func initContextRefsTx(tx *sql.Tx, version int) error {
	if version >= 14 {
		return ensureContextRefsIndexesTx(tx)
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS managed_context_refs(
		owner_kind TEXT NOT NULL CHECK(owner_kind IN ('job','lock')),
		owner_id TEXT NOT NULL,
		refs_json BLOB NOT NULL,
		PRIMARY KEY(owner_kind, owner_id))`); err != nil {
		return err
	}
	var rows int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM managed_context_refs`).Scan(&rows); err != nil {
		return fmt.Errorf("managed schema14 managed_context_refs: %w", err)
	}
	if rows != 0 {
		return errors.New("managed schema14 pre-existing managed_context_refs rows")
	}
	if err := ensureContextRefsIndexesTx(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO schema_migrations(version,identity) VALUES(14,'context-refs-v14')`); err != nil {
		return err
	}
	if err := checkContextRefsSchemaTx(tx); err != nil {
		return err
	}
	_, err := tx.Exec(`PRAGMA user_version=14`)
	return err
}

func insertContextRefsTx(tx *sql.Tx, kind, ownerID string, refs []string) error {
	if len(refs) == 0 {
		return nil
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO managed_context_refs(owner_kind,owner_id,refs_json) VALUES(?,?,?)`, kind, ownerID, raw)
	return err
}

type contextRefsQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// contextRefsTx reads one stored list closed. No row is an absence.
func contextRefsTx(q contextRefsQuerier, kind, ownerID string) ([]string, error) {
	var raw []byte
	err := q.QueryRow(`SELECT refs_json FROM managed_context_refs WHERE owner_kind=? AND owner_id=?`, kind, ownerID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var value json.RawMessage
	if err := decoder.Decode(&value); err != nil {
		return nil, ErrInvalid
	}
	var tail json.RawMessage
	if err := decoder.Decode(&tail); err != io.EOF {
		return nil, ErrInvalid
	}
	return DecodeContextRefs(value)
}
