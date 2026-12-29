package main

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func bindingDB(t *testing.T, f bindingFixture) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(f.dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

// Exercise the actual device handlers at the point after their household read.
// An independent parent writer commits before their attempted household write.
func TestBindingsDeviceWritesRejectStaleSnapshot(t *testing.T) {
	for _, route := range []string{"ack", "enroll"} {
		for _, change := range []string{"profile", "device-revoke", "approval-revoke"} {
			t.Run(route+"/"+change, func(t *testing.T) {
				f := bindingSetup(t, true)
				if _, err := f.h.db.Exec("PRAGMA journal_mode=WAL"); err != nil {
					t.Fatal(err)
				}
				parentOK(t, f.dir, f.h.key, f.approveArgs()...)
				other := start(t, f.dir)
				body, token := obj{"revision": 1}, f.token
				if route == "enroll" {
					call(t, other, f.session, "/api/revoke", obj{"id": f.d["id"]}, 200, nil)
					var invite obj
					call(t, other, f.session, "/api/invite", obj{"id": f.d["id"]}, 200, &invite)
					body, token = obj{"invite": invite["invite"]}, ""
				}
				var committed []byte
				calls := 0
				f.h.now = func() time.Time {
					calls++
					switch change {
					case "profile":
						f.a["paused"] = true
						call(t, other, f.session, "/api/profiles", f.a, 200, nil)
					case "device-revoke":
						call(t, other, f.session, "/api/revoke", obj{"id": f.d["id"]}, 200, nil)
					case "approval-revoke":
						revision := "1"
						if route == "enroll" {
							revision = "2"
						}
						var out bytes.Buffer
						if err := runBindingCLI(f.dir, []string{"bindings-revoke", f.d["id"].(string), revision}, strings.NewReader(f.h.key), &out); err != nil {
							t.Fatal("independent CLI revoke failed")
						}
					}
					committed = householdBytes(t, other)
					return time.Now()
				}
				call(t, f.h, token, "/api/"+route, body, 500, nil)
				if calls != 1 || !bytes.Equal(committed, householdBytes(t, other)) {
					t.Fatal("stale device write overwrote committed parent state")
				}
			})
		}
	}
}

func TestBindingsIndependentParentTransactions(t *testing.T) {
	for _, journal := range []string{"DELETE", "WAL"} {
		t.Run(journal, func(t *testing.T) {
			f := bindingSetup(t, true)
			if _, err := f.h.db.Exec("PRAGMA journal_mode=" + journal); err != nil {
				t.Fatal(err)
			}
			first, err := f.h.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer first.Rollback()
			second, err := bindingDB(t, f).Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer second.Rollback()
			// Establish the same old snapshot for two independent CLI writers.
			for _, tx := range []*sql.Tx{first, second} {
				var raw []byte
				if err := tx.QueryRow("SELECT state FROM household WHERE id=1").Scan(&raw); err != nil {
					t.Fatal(err)
				}
			}
			c, err := parseBindingCommand(f.approveArgs())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := executeBindingCommand(first, c, f.h.key); err != nil {
				t.Fatal("first writer failed")
			}
			if journal == "WAL" {
				if err := first.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := executeBindingCommand(second, c, f.h.key); err == nil {
				t.Fatal("competing writer accepted stale snapshot")
			}
			if err := second.Rollback(); err != nil {
				t.Fatal(err)
			}
			if journal == "DELETE" {
				if err := first.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			if inspectBindings(t, f, f.d["id"].(string))["approvalRevision"] != float64(1) {
				t.Fatal("competing writer changed approval")
			}
		})
	}
}

func TestBindingsCLIRejectsCommittedConcurrentChange(t *testing.T) {
	for _, change := range []string{"profile", "device", "device-revoke", "approval-revoke"} {
		t.Run(change, func(t *testing.T) {
			f := bindingSetup(t, true)
			if _, err := f.h.db.Exec("PRAGMA journal_mode=WAL"); err != nil {
				t.Fatal(err)
			}
			parentOK(t, f.dir, f.h.key, f.approveArgs()...)
			tx, err := bindingDB(t, f).Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			var raw []byte
			if err := tx.QueryRow("SELECT state FROM household WHERE id=1").Scan(&raw); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "profile":
				f.a["paused"] = true
				call(t, f.h, f.session, "/api/profiles", f.a, 200, nil)
			case "device":
				call(t, f.h, f.session, "/api/devices", obj{"id": f.d["id"], "revision": 1, "name": "Synthetic edited", "profileIds": []string{f.a["id"].(string)}}, 200, nil)
			case "device-revoke":
				call(t, f.h, f.session, "/api/revoke", obj{"id": f.d["id"]}, 200, nil)
			case "approval-revoke":
				parentOK(t, f.dir, f.h.key, "bindings-revoke", f.d["id"].(string), "1")
			}
			args := f.approveArgs()
			args[3] = "1"
			c, err := parseBindingCommand(args)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := executeBindingCommand(tx, c, f.h.key); err == nil {
				t.Fatal("old parent snapshot accepted approval after concurrent change")
			}
			tx.Rollback()
			if inspectBindings(t, f, f.d["id"].(string))["approved"] != false {
				t.Fatal("concurrent revocation lost")
			}
		})
	}
}

func TestBindingsInvalidationFailureRollsBackEdit(t *testing.T) {
	f := bindingSetup(t, true)
	parentOK(t, f.dir, f.h.key, f.approveArgs()...)
	before := householdBytes(t, f.h)
	if _, err := f.h.db.Exec("CREATE TRIGGER reject_invalidation BEFORE UPDATE ON uid_approvals BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
		t.Fatal(err)
	}
	f.a["paused"] = true
	call(t, f.h, f.session, "/api/profiles", f.a, 500, nil)
	if !bytes.Equal(before, householdBytes(t, f.h)) || inspectBindings(t, f, f.d["id"].(string))["approved"] != true {
		t.Fatal("failed invalidation partially committed")
	}
}

func TestBindingsParentEditRejectsConcurrentApproval(t *testing.T) {
	f := bindingSetup(t, true)
	if _, err := f.h.db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		t.Fatal(err)
	}
	before := householdBytes(t, f.h)
	calls := 0
	f.h.now = func() time.Time {
		calls++
		if calls == 2 {
			// The parent's authorization has established its read snapshot. An
			// independent CLI now commits an approval of that exact policy.
			var out bytes.Buffer
			if err := runBindingCLI(f.dir, f.approveArgs(), strings.NewReader(f.h.key), &out); err != nil {
				t.Fatal("concurrent approval failed")
			}
		}
		return time.Now()
	}
	f.a["paused"] = true
	call(t, f.h, f.session, "/api/profiles", f.a, 500, nil)
	if calls != 2 || !bytes.Equal(before, householdBytes(t, f.h)) || inspectBindings(t, f, f.d["id"].(string))["approved"] != true {
		t.Fatal("parent edit overwrote concurrent approval")
	}
}

func TestBindingsFailedCommitLeavesNoApproval(t *testing.T) {
	f := bindingSetup(t, true)
	reader, err := bindingDB(t, f).Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback()
	var raw []byte
	if err := reader.QueryRow("SELECT state FROM household WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	writer, err := f.h.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	c, err := parseBindingCommand(f.approveArgs())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executeBindingCommand(writer, c, f.h.key); err != nil {
		t.Fatal("write failed before commit test")
	}
	if err := writer.Commit(); err == nil {
		t.Fatal("commit unexpectedly succeeded with independent reader lock")
	}
	reader.Rollback()
	// modernc's failed commit must roll back before the connection is reused.
	if inspectBindings(t, f, f.d["id"].(string))["approvalRevision"] != float64(0) {
		t.Fatal("failed commit left approvals")
	}
}
