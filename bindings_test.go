package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBindingsRevoke(t *testing.T) {
	f := bindingSetup(t, true)
	parentOK(t, f.dir, f.h.key, f.approveArgs()...)
	id := f.d["id"].(string)
	for _, args := range [][]string{{"bindings-revoke"}, {"bindings-revoke", id}, {"bindings-revoke", id, "0"}, {"bindings-revoke", "missing", "1"}, {"bindings-revoke", id, "1", "extra"}, {"bindings-revoke", id, "-1"}} {
		parentDenied(t, f.dir, f.h.key, args...)
	}
	parentDenied(t, f.dir, f.token, "bindings-revoke", id, "1")
	if out := parentOK(t, f.dir, f.h.key, "bindings-revoke", id, "1"); out != "" {
		t.Fatal("revoke must be silent")
	}
	f.h.db.Close()
	f.h = start(t, f.dir)
	got := inspectBindings(t, f, id)
	if got["approved"] != false || got["approvalRevision"] != float64(2) || len(got["assignments"].([]any)) != 0 {
		t.Fatal("revocation did not persist")
	}
	parentDenied(t, f.dir, f.h.key, f.approveArgs()...)
	parentDenied(t, f.dir, f.h.key, "bindings-revoke", id, "1")
	args := f.approveArgs()
	args[3] = "2"
	parentOK(t, f.dir, f.h.key, args...)
	if inspectBindings(t, f, id)["approvalRevision"] != float64(3) {
		t.Fatal("fresh approval failed")
	}
}

func TestBindingsEditsInvalidateWithoutResurrection(t *testing.T) {
	for _, change := range []string{"profile", "device", "revoke"} {
		t.Run(change, func(t *testing.T) {
			f := bindingSetup(t, true)
			parentOK(t, f.dir, f.h.key, f.approveArgs()...)
			siblingArgs := []string{"bindings-approve", f.sibling["id"].(string), "1", "0", "1001", f.b["id"].(string), "1"}
			parentOK(t, f.dir, f.h.key, siblingArgs...)
			before := householdBytes(t, f.h)
			switch change {
			case "profile":
				f.a["paused"] = true
				call(t, f.h, f.session, "/api/profiles", f.a, 200, nil)
			case "device":
				call(t, f.h, f.session, "/api/devices", obj{"id": f.d["id"], "revision": 1, "name": "Synthetic renamed", "profileIds": []string{f.a["id"].(string)}}, 200, nil)
			case "revoke":
				call(t, f.h, f.session, "/api/revoke", obj{"id": f.d["id"]}, 200, nil)
			}
			parentDenied(t, f.dir, f.h.key, f.approveArgs()...)
			args := f.approveArgs()
			args[3] = "2"
			parentDenied(t, f.dir, f.h.key, args...)
			got := inspectBindings(t, f, f.d["id"].(string))
			if got["approved"] != false || got["approvalRevision"] != float64(2) {
				t.Fatal("edit did not invalidate approval generation")
			}
			if inspectBindings(t, f, f.sibling["id"].(string))["approved"] != true {
				t.Fatal("unrelated sibling invalidated")
			}
			if change == "revoke" {
				var invite, auth obj
				call(t, f.h, f.session, "/api/invite", obj{"id": f.d["id"]}, 200, &invite)
				call(t, f.h, "", "/api/enroll", obj{"invite": invite["invite"]}, 200, &auth)
				if inspectBindings(t, f, f.d["id"].(string))["approved"] != false {
					t.Fatal("re-enrollment resurrected approval")
				}
			}
			// A partial state rollback cannot reactivate a tombstone in the current
			// approval table. Whole database rollback remains a separate blocker.
			if _, err := f.h.db.Exec("UPDATE household SET state=? WHERE id=1", before); err != nil {
				t.Fatal(err)
			}
			f.h.db.Close()
			f.h = start(t, f.dir)
			if inspectBindings(t, f, f.d["id"].(string))["approved"] != false {
				t.Fatal("state rollback resurrected invalidated approvals")
			}
		})
	}
}

func TestBindingsHTTPWritesForbidden(t *testing.T) {
	f := bindingSetup(t, true)
	for _, path := range []string{"/api/bindings-approve", "/api/bindings-revoke"} {
		for _, key := range []string{"", f.h.key, f.session, f.token} {
			for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
				r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
				r.RemoteAddr = "127.0.0.1:1234"
				r.Header.Set("Authorization", "Bearer "+key)
				r.Header.Set("X-Forwarded-For", "127.0.0.1")
				w := httptest.NewRecorder()
				f.h.ServeHTTP(w, r)
				if w.Code != 403 {
					t.Fatalf("assignment write route returned %d", w.Code)
				}
				requireParentErrorOnly(t, w)
			}
		}
	}
}

type bindingFixture struct {
	dir                          string
	h                            *hub
	a, b, d, sibling             obj
	token, siblingToken, session string
}

func bindingSetup(t *testing.T, claim bool) bindingFixture {
	t.Helper()
	f := bindingFixture{dir: t.TempDir()}
	f.h = start(t, f.dir)
	f.a = addChild(t, f.h, "Synthetic A")
	f.b = addChild(t, f.h, "Synthetic B")
	f.d = addDevice(t, f.h, f.a["id"].(string), f.b["id"].(string))
	f.sibling = addDevice(t, f.h, f.b["id"].(string))
	enroll := func(d obj) string {
		var invite, auth obj
		call(t, f.h, f.h.key, "/api/invite", obj{"id": d["id"]}, 200, &invite)
		call(t, f.h, "", "/api/enroll", obj{"invite": invite["invite"]}, 200, &auth)
		return auth["token"].(string)
	}
	f.token, f.siblingToken = enroll(f.d), enroll(f.sibling)
	if claim {
		code := localParent(t, f.dir, "", "setup-code")
		localParent(t, f.dir, code, "claim", "UTC")
		f.session = localParent(t, f.dir, f.h.key, "login")
	}
	return f
}

func (f bindingFixture) approveArgs() []string {
	return []string{"bindings-approve", f.d["id"].(string), "1", "0", "1001", f.a["id"].(string), "1", "1002", f.b["id"].(string), "1"}
}

func inspectBindings(t *testing.T, f bindingFixture, device string) obj {
	t.Helper()
	raw := parentOK(t, f.dir, f.h.key+"\n", "bindings-inspect", device)
	var result obj
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestBindingsApproveInspectRestartPreservesHousehold(t *testing.T) {
	f := bindingSetup(t, true)
	before := householdBytes(t, f.h)
	keyBefore := f.h.key
	var parentBefore string
	if err := f.h.db.QueryRow("SELECT json_array(time_zone,setup_digest,setup_expires,session_digest,session_expires) FROM parent_access").Scan(&parentBefore); err != nil {
		t.Fatal(err)
	}
	if out := parentOK(t, f.dir, f.h.key+"\n", f.approveArgs()...); out != "" {
		t.Fatal("approval must be silent")
	}
	f.h.db.Close()
	f.h = start(t, f.dir)
	var parentAfter string
	if err := f.h.db.QueryRow("SELECT json_array(time_zone,setup_digest,setup_expires,session_digest,session_expires) FROM parent_access").Scan(&parentAfter); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, householdBytes(t, f.h)) || parentBefore != parentAfter || keyBefore != f.h.key {
		t.Fatal("CLI or restart changed household/parent data")
	}
	got := inspectBindings(t, f, f.d["id"].(string))
	if got["snapshotVersion"] != float64(1) || got["deviceId"] != f.d["id"] || got["policyRevision"] != float64(1) || got["approvalRevision"] != float64(1) || got["approved"] != true {
		t.Fatal("wrong approval metadata")
	}
	assignments := got["assignments"].([]any)
	if len(assignments) != 2 || assignments[0].(obj)["uid"] != float64(1001) || assignments[0].(obj)["profileId"] != f.a["id"] || assignments[0].(obj)["profileRevision"] != float64(1) {
		t.Fatal("lost exact assignment")
	}
	sibling := inspectBindings(t, f, f.sibling["id"].(string))
	if sibling["approved"] != false || len(sibling["assignments"].([]any)) != 0 {
		t.Fatal("sibling mapping leaked")
	}
	for _, path := range []string{f.dir, filepath.Join(f.dir, "hub.db")} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("unprotected binding storage")
		}
	}
}

func TestBindingsApprovalValidation(t *testing.T) {
	f := bindingSetup(t, false)
	parentDenied(t, f.dir, f.h.key, f.approveArgs()...)
	code := localParent(t, f.dir, "", "setup-code")
	localParent(t, f.dir, code, "claim", "UTC")
	f.session = localParent(t, f.dir, f.h.key, "login")
	for _, secret := range []string{"", "wrong", randomKey(), f.token, f.session, f.h.key + "\nextra"} {
		parentDenied(t, f.dir, secret, f.approveArgs()...)
		parentDenied(t, f.dir, secret, "bindings-inspect", f.d["id"].(string))
	}
	for _, mutation := range []struct {
		index int
		value string
	}{
		{1, "missing"}, {1, f.sibling["id"].(string)}, {2, "0"}, {2, "2"}, {2, "9007199254740992"}, {3, "1"},
		{4, "0"}, {4, "-1"}, {4, "4294967296"}, {4, "1.5"}, {4, "+1"}, {4, "01"}, {4, " 1"}, {4, "1e3"},
		{5, "missing"}, {6, "0"}, {6, "2"}, {7, "1001"}, {8, f.a["id"].(string)},
	} {
		args := f.approveArgs()
		args[mutation.index] = mutation.value
		parentDenied(t, f.dir, f.h.key, args...)
	}
	for _, args := range [][]string{{"bindings-approve"}, f.approveArgs()[:4], f.approveArgs()[:6], append(f.approveArgs(), "extra"), {"bindings-inspect"}, {"bindings-inspect", "missing"}, {"bindings-inspect", f.d["id"].(string), "extra"}} {
		parentDenied(t, f.dir, f.h.key, args...)
	}
	tooMany := f.approveArgs()[:4]
	for range 101 {
		tooMany = append(tooMany, "1001", f.a["id"].(string), "1")
	}
	parentDenied(t, f.dir, f.h.key, tooMany...)
	got := inspectBindings(t, f, f.d["id"].(string))
	if got["approvalRevision"] != float64(0) || got["approved"] != false {
		t.Fatal("invalid input wrote approvals")
	}
	args := f.approveArgs()
	args[4] = "4294967295"
	parentOK(t, f.dir, f.h.key+"\r\n", args...)
	parentDenied(t, f.dir, f.h.key, args...) // stale competing parent approval
	args[3] = "1"
	args[4] = "1"
	args = args[:7] // replacement removes omitted mappings, not a partial merge
	parentOK(t, f.dir, f.h.key, args...)
	got = inspectBindings(t, f, f.d["id"].(string))
	if got["approvalRevision"] != float64(2) || len(got["assignments"].([]any)) != 1 {
		t.Fatal("replacement must advance revision")
	}
	encoded, _ := json.Marshal(got)
	for _, secret := range []string{f.h.key, f.token, f.session, digest(f.token)} {
		if strings.Contains(string(encoded), secret) {
			t.Fatal("inspection leaked credential")
		}
	}
}

func TestBindingsCLIRequiresExistingDatabase(t *testing.T) {
	for _, absent := range []string{"directory", "database"} {
		for _, args := range [][]string{{"bindings-inspect", "synthetic-device"}, {"bindings-revoke", "synthetic-device", "0"}, {"bindings-approve", "synthetic-device", "1", "0", "1001", "synthetic-profile", "1"}} {
			dir := t.TempDir()
			if absent == "directory" {
				dir = filepath.Join(dir, "absent")
			}
			parentDenied(t, dir, randomKey(), args...)
			if _, err := os.Stat(filepath.Join(dir, "hub.db")); !os.IsNotExist(err) {
				t.Fatal("binding command initialized a database")
			}
			if absent == "directory" {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("binding command created storage")
				}
			}
		}
	}
}
