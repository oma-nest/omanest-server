package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Passing confirms the unresolved #236 production blocker extends to #240.
// Database-only generations/tombstones are NOT a durable freshness anchor.
func TestBindingsRestoreRollbackProductionBlocker(t *testing.T) {
	for _, change := range []string{"approval-revoke", "assignment-replace", "profile-edit", "device-revoke"} {
		t.Run(change, func(t *testing.T) {
			f := bindingSetup(t, true)
			parentOK(t, f.dir, f.h.key, f.approveArgs()...)
			if err := f.h.db.Close(); err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(privateDir(t), "snapshot.db")
			if err := backupHub(f.dir, destination); err != nil {
				t.Fatal(err)
			}
			f.h = start(t, f.dir)
			switch change {
			case "approval-revoke":
				parentOK(t, f.dir, f.h.key, "bindings-revoke", f.d["id"].(string), "1")
			case "assignment-replace":
				args := f.approveArgs()
				args[3] = "1"
				args[4] = "1003"
				parentOK(t, f.dir, f.h.key, args...)
			case "profile-edit":
				f.a["paused"] = true
				call(t, f.h, f.session, "/api/profiles", f.a, 200, nil)
			case "device-revoke":
				call(t, f.h, f.session, "/api/revoke", obj{"id": f.d["id"]}, 200, nil)
			}
			current := inspectBindings(t, f, f.d["id"].(string))
			if current["approvalRevision"] != float64(2) {
				t.Fatal("source transition failed")
			}
			if change == "assignment-replace" {
				if current["assignments"].([]any)[0].(obj)["uid"] != float64(1003) {
					t.Fatal("source did not replace mapping")
				}
			} else if current["approved"] != false {
				t.Fatal("source retained invalid approval")
			}
			if err := f.h.db.Close(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(destination)
			if err != nil {
				t.Fatal(err)
			}
			restoredDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(restoredDir, "hub.db"), data, 0600); err != nil {
				t.Fatal(err)
			}
			restored := start(t, restoredDir)
			var got obj
			call(t, restored, f.token, approvalsPath, nil, 200, &got)
			if got["approved"] != true || got["approvalRevision"] != float64(1) || got["policyRevision"] != float64(1) || got["assignments"].([]any)[0].(obj)["uid"] != float64(1001) {
				t.Fatal("expected to reproduce rolled-back approval")
			}
			t.Log("UNRESOLVED PRODUCTION BLOCKER: restored database resurrected an obsolete UID approval; database-only revocation and revision history roll back too")
		})
	}
}
