package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// This is a reproduction of an UNRESOLVED PRODUCTION BLOCKER, NOT a test of
// rollback protection. A passing test means an actual restored snapshot still
// resurrects a bearer rejected by the current database. Replace these assertions
// with rejection once a separately durable freshness anchor/migration is agreed.
func TestParentRestoreRollbackProductionBlocker(t *testing.T) {
	for _, snapshot := range []string{"legacy-without-parent-access", "before-logout", "before-replacement"} {
		t.Run(snapshot, func(t *testing.T) {
			dir := t.TempDir()
			h := start(t, dir)
			p := addChild(t, h, "Synthetic restore profile")
			want := householdBytes(t, h)
			bearer := h.key
			if snapshot == "legacy-without-parent-access" {
				if _, err := h.db.Exec("DROP TABLE parent_access"); err != nil {
					t.Fatal(err)
				}
			} else {
				code := localParent(t, dir, "", "setup-code")
				localParent(t, dir, code, "claim", "UTC")
				bearer = localParent(t, dir, h.key, "login")
			}
			if err := h.db.Close(); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(privateDir(t), "snapshot.db")
			if err := backupHub(dir, dest); err != nil {
				t.Fatal(err)
			}
			switch snapshot {
			case "legacy-without-parent-access":
				code := localParent(t, dir, "", "setup-code")
				localParent(t, dir, code, "claim", "UTC")
			case "before-logout":
				localParent(t, dir, bearer, "logout")
			case "before-replacement":
				localParent(t, dir, h.key, "login")
			}
			h = start(t, dir)
			p["paused"] = true
			call(t, h, bearer, "/api/profiles", p, 401, nil)
			if !bytes.Equal(want, householdBytes(t, h)) {
				t.Fatal("source changed after rejected write")
			}
			if err := h.db.Close(); err != nil {
				t.Fatal(err)
			}
			// Restore the backup BYTES into separate storage, not the source DB.
			data, err := os.ReadFile(dest)
			if err != nil {
				t.Fatal(err)
			}
			restoredDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(restoredDir, "hub.db"), data, 0600); err != nil {
				t.Fatal(err)
			}
			restored := start(t, restoredDir)
			if !bytes.Equal(want, householdBytes(t, restored)) || restored.key != h.key {
				t.Fatal("restore did not preserve household and legacy key")
			}
			call(t, restored, bearer, "/api/profiles", p, 200, nil)
			if bytes.Equal(want, householdBytes(t, restored)) {
				t.Fatal("expected to reproduce resurrected bearer mutation")
			}
			t.Log("UNRESOLVED PRODUCTION BLOCKER: restored database resurrected a revoked bearer and accepted a mutation; rollback protection is absent")
		})
	}
}
