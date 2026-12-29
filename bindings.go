package main

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// These are asserted numbers, not authenticated OS accounts. No client adapter
// may treat this local preview as proof of identity, privileges or freshness.
const maxBindingRevision = 9007199254740991 // exact in JSON number consumers

type uidAssignment struct {
	UID             uint32 `json:"uid"`
	ProfileID       string `json:"profileId"`
	ProfileRevision int64  `json:"profileRevision"`
}

type approvalSnapshot struct {
	SnapshotVersion  int             `json:"snapshotVersion"`
	DeviceID         string          `json:"deviceId"`
	PolicyRevision   int64           `json:"policyRevision"`
	ApprovalRevision int64           `json:"approvalRevision"`
	Approved         bool            `json:"approved"`
	Assignments      []uidAssignment `json:"assignments"`
}

func (h *hub) initUIDApprovals() error {
	_, err := h.db.Exec(`CREATE TABLE IF NOT EXISTS uid_approvals (
		device_id TEXT PRIMARY KEY,
		revision INTEGER NOT NULL CHECK(revision BETWEEN 1 AND 9007199254740991),
		policy_revision INTEGER NOT NULL CHECK(policy_revision BETWEEN 1 AND 9007199254740991),
		token_digest TEXT NOT NULL,
		active INTEGER NOT NULL CHECK(active IN (0,1)),
		assignments BLOB NOT NULL
	)`)
	return err
}

type bindingCommand struct {
	action, deviceID                 string
	policyRevision, expectedRevision int64
	assignments                      []uidAssignment
}

// Canonical unsigned decimal only; reject signs, fractions, padding and overflow.
func bindingNumber(s string, max uint64) (uint64, bool) {
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil && n <= max && strconv.FormatUint(n, 10) == s
}

func parseBindingCommand(args []string) (bindingCommand, error) {
	c := bindingCommand{}
	if len(args) < 2 || len(args[1]) == 0 || len(args[1]) > 128 {
		return c, errParentCommand
	}
	c.action, c.deviceID = args[0], args[1]
	switch c.action {
	case "bindings-inspect":
		if len(args) != 2 {
			return c, errParentCommand
		}
	case "bindings-revoke":
		if len(args) != 3 {
			return c, errParentCommand
		}
		revision, ok := bindingNumber(args[2], maxBindingRevision)
		if !ok {
			return c, errParentCommand
		}
		c.expectedRevision = int64(revision)
	case "bindings-approve":
		if len(args) < 7 || len(args) > 304 || (len(args)-4)%3 != 0 {
			return c, errParentCommand
		}
		policy, ok := bindingNumber(args[2], maxBindingRevision)
		if !ok || policy == 0 {
			return c, errParentCommand
		}
		revision, ok := bindingNumber(args[3], maxBindingRevision)
		if !ok {
			return c, errParentCommand
		}
		c.policyRevision, c.expectedRevision = int64(policy), int64(revision)
		for i := 4; i < len(args); i += 3 {
			uid, ok := bindingNumber(args[i], 1<<32-1)
			if !ok || uid == 0 {
				return c, errParentCommand
			}
			rev, ok := bindingNumber(args[i+2], maxBindingRevision)
			if !ok || rev == 0 {
				return c, errParentCommand
			}
			c.assignments = append(c.assignments, uidAssignment{uint32(uid), args[i+1], int64(rev)})
		}
	default:
		return c, errParentCommand
	}
	return c, nil
}

func validAssignments(s *state, d *device, assignments []uidAssignment) bool {
	if len(assignments) == 0 || len(assignments) > 100 {
		return false
	}
	uids, profiles := map[uint32]bool{}, map[string]bool{}
	for _, a := range assignments {
		i := s.index(a.ProfileID)
		if a.UID == 0 || uids[a.UID] || profiles[a.ProfileID] || i < 0 || !slices.Contains(d.ProfileIDs, a.ProfileID) || a.ProfileRevision <= 0 || a.ProfileRevision > maxBindingRevision || int64(s.Profiles[i].Revision) != a.ProfileRevision {
			return false
		}
		uids[a.UID], profiles[a.ProfileID] = true, true
	}
	return true
}

func readApproval(tx *sql.Tx, s *state, d *device) (approvalSnapshot, error) {
	result := approvalSnapshot{SnapshotVersion: 1, DeviceID: d.ID, PolicyRevision: int64(d.Revision), Assignments: []uidAssignment{}}
	if d.Revision <= 0 || int64(d.Revision) > maxBindingRevision {
		return result, errParentCommand
	}
	var pinned int64
	var token string
	var active bool
	var raw []byte
	err := tx.QueryRow(`SELECT revision,policy_revision,token_digest,active,assignments FROM uid_approvals WHERE device_id=?`, d.ID).Scan(&result.ApprovalRevision, &pinned, &token, &active, &raw)
	if err == sql.ErrNoRows {
		return result, nil
	}
	if err != nil {
		return result, errParentCommand
	}
	var assignments []uidAssignment
	if json.Unmarshal(raw, &assignments) != nil {
		return result, errParentCommand
	}
	if active && d.Paired && token != "" && token == s.Credentials[d.ID].Token && pinned == int64(d.Revision) && validAssignments(s, d, assignments) {
		result.Approved, result.Assignments = true, assignments
	}
	return result, nil
}

// This read-only preview is a single authorized SQLite snapshot, not signed
// evidence or an anti-rollback protocol. Never select a device from input IDs.
func (h *hub) serveUIDApprovals(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		fail(w, 405, "Read-only preview")
		return
	}
	if r.URL.RawQuery != "" {
		fail(w, 400, "Query parameters are not supported")
		return
	}
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(key) != 43 {
		fail(w, 401, "Invalid device token")
		return
	}
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Storage unavailable")
		return
	}
	defer tx.Rollback()
	var raw []byte
	var zone string
	var s state
	if err := tx.QueryRowContext(r.Context(), `SELECT state,time_zone FROM household JOIN parent_access USING(id) WHERE id=1`).Scan(&raw, &zone); err != nil || json.Unmarshal(raw, &s) != nil {
		fail(w, 500, "Storage unavailable")
		return
	}
	if zone == "" {
		fail(w, 403, "Claim household locally first")
		return
	}
	var client *device
	for id, c := range s.Credentials {
		if c.Token == digest(key) {
			client = s.device(id)
			break
		}
	}
	if client == nil || !client.Paired {
		fail(w, 401, "Invalid device token")
		return
	}
	result, err := readApproval(tx, &s, client)
	if err != nil {
		fail(w, 500, "Storage unavailable")
		return
	}
	if err := tx.Commit(); err != nil {
		fail(w, 500, "Storage unavailable")
		return
	}
	reply(w, 200, result)
}

// All authorization, household reads, revision checks and writes use one SQLite
// transaction. Independent CLI writers are fenced by SQLite, never just h.mu.
// Busy/snapshot/commit failures are returned; no stale decision is retried.
func executeBindingCommand(tx *sql.Tx, c bindingCommand, secret string) (approvalSnapshot, error) {
	var empty approvalSnapshot
	var key, zone string
	var raw []byte
	if err := tx.QueryRow(`SELECT parent,state,time_zone FROM household JOIN parent_access USING(id) WHERE id=1`).Scan(&key, &raw, &zone); err != nil || zone == "" || subtle.ConstantTimeCompare([]byte(key), []byte(secret)) != 1 {
		return empty, errParentCommand
	}
	var s state
	if json.Unmarshal(raw, &s) != nil {
		return empty, errParentCommand
	}
	d := s.device(c.deviceID)
	if d == nil || d.Revision <= 0 || int64(d.Revision) > maxBindingRevision {
		return empty, errParentCommand
	}
	current, err := readApproval(tx, &s, d)
	if err != nil {
		return empty, err
	}
	if c.action == "bindings-inspect" {
		return current, nil
	}
	if c.expectedRevision != current.ApprovalRevision || current.ApprovalRevision >= maxBindingRevision {
		return empty, errParentCommand
	}
	active, token := false, ""
	if c.action == "bindings-approve" {
		if c.policyRevision != int64(d.Revision) || !d.Paired || s.Credentials[d.ID].Token == "" || !validAssignments(&s, d, c.assignments) {
			return empty, errParentCommand
		}
		active, token = true, s.Credentials[d.ID].Token
	} else if c.action == "bindings-revoke" {
		c.assignments = []uidAssignment{}
	} else {
		return empty, errParentCommand
	}
	encoded, err := json.Marshal(c.assignments)
	if err != nil {
		return empty, errParentCommand
	}
	_, err = tx.Exec(`INSERT INTO uid_approvals(device_id,revision,policy_revision,token_digest,active,assignments) VALUES(?,?,?,?,?,?)
		ON CONFLICT(device_id) DO UPDATE SET revision=excluded.revision,policy_revision=excluded.policy_revision,token_digest=excluded.token_digest,active=excluded.active,assignments=excluded.assignments`, d.ID, current.ApprovalRevision+1, d.Revision, token, active, encoded)
	if err != nil {
		return empty, errParentCommand
	}
	return empty, nil
}

// Keep the generation as a tombstone so stale parents cannot recreate a revoked
// set. This fences state-only rollback, NOT restoration of an older entire DB.
func invalidateApprovals(tx *sql.Tx, deviceID string) error {
	_, err := tx.Exec(`UPDATE uid_approvals SET revision=revision+1,active=0,token_digest='',assignments='[]' WHERE device_id=? AND active=1`, deviceID)
	return err
}

func runBindingCLI(dir string, args []string, in io.Reader, out io.Writer) error {
	c, err := parseBindingCommand(args)
	if err != nil {
		return err
	}
	secret, err := readParentSecret(in)
	if err != nil {
		return err
	}
	// Assignment administration never bootstraps a new household. openHub still
	// performs the full ownership, ancestor, link and permission checks.
	info, err := os.Lstat(filepath.Join(dir, "hub.db"))
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errParentCommand
	}
	h, err := openHub(dir)
	if err != nil {
		return errParentCommand
	}
	defer h.db.Close()
	tx, err := h.db.Begin()
	if err != nil {
		return errParentCommand
	}
	defer tx.Rollback()
	result, err := executeBindingCommand(tx, c, secret)
	if err != nil {
		return errParentCommand
	}
	if err := tx.Commit(); err != nil {
		return errParentCommand
	}
	if c.action == "bindings-inspect" {
		return json.NewEncoder(out).Encode(result)
	}
	return nil
}
