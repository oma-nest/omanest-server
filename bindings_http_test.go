package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

const approvalsPath = "/api/uid-approvals"

func TestBindingsDevicePreview(t *testing.T) {
	f := bindingSetup(t, true)
	var policyBefore, policyAfter obj
	call(t, f.h, f.token, "/api/policy", nil, 200, &policyBefore)
	parentOK(t, f.dir, f.h.key, f.approveArgs()...)
	var got obj
	call(t, f.h, f.token, approvalsPath, nil, 200, &got)
	want := inspectBindings(t, f, f.d["id"].(string))
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Fatal("device did not receive its complete CLI approval snapshot")
	}
	parentOK(t, f.dir, f.h.key, "bindings-approve", f.sibling["id"].(string), "1", "0", "1004", f.b["id"].(string), "1")
	call(t, f.h, f.siblingToken, approvalsPath, nil, 200, &got)
	if got["deviceId"] != f.sibling["id"] || got["approved"] != true || len(got["assignments"].([]any)) != 1 || got["assignments"].([]any)[0].(obj)["uid"] != float64(1004) || got["assignments"].([]any)[0].(obj)["profileId"] != f.b["id"] {
		t.Fatal("sibling mapping leaked")
	}
	for _, secret := range []string{"", "wrong", f.h.key, f.session} {
		call(t, f.h, secret, approvalsPath, nil, 401, nil)
	}
	call(t, f.h, f.token, approvalsPath+"?deviceId="+f.sibling["id"].(string), nil, 400, nil)
	for _, secret := range []string{f.token, f.session, f.h.key, ""} {
		for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
			r := httptest.NewRequest(method, approvalsPath, strings.NewReader(`{"uid":1001}`))
			r.Header.Set("Authorization", "Bearer "+secret)
			w := httptest.NewRecorder()
			f.h.ServeHTTP(w, r)
			if w.Code != 405 {
				t.Fatalf("device assignment write returned %d", w.Code)
			}
			requireParentErrorOnly(t, w)
		}
	}
	call(t, f.h, f.token, "/api/policy", nil, 200, &policyAfter)
	a, _ = json.Marshal(policyBefore)
	b, _ = json.Marshal(policyAfter)
	if string(a) != string(b) || len(policyAfter) != 4 || policyAfter["schemaVersion"] != float64(1) {
		t.Fatal("schema-1 policy changed")
	}
	f.a["paused"] = true
	call(t, f.h, f.session, "/api/profiles", f.a, 200, nil)
	call(t, f.h, f.token, approvalsPath, nil, 200, &got)
	if got["approved"] != false || got["policyRevision"] != float64(2) || got["approvalRevision"] != float64(2) || len(got["assignments"].([]any)) != 0 {
		t.Fatal("stale mapping exposed")
	}
	call(t, f.h, f.session, "/api/revoke", obj{"id": f.d["id"]}, 200, nil)
	call(t, f.h, f.token, approvalsPath, nil, 401, nil)
}

func TestBindingsPreviewRequiresClaimAndCurrentPins(t *testing.T) {
	f := bindingSetup(t, false)
	call(t, f.h, f.token, approvalsPath, nil, 403, nil)
	code := localParent(t, f.dir, "", "setup-code")
	localParent(t, f.dir, code, "claim", "UTC")
	parentOK(t, f.dir, f.h.key, f.approveArgs()...)
	before := householdBytes(t, f.h)
	for _, mutation := range []string{"profile-forward", "profile-backward", "policy-forward", "policy-backward", "unassigned", "different-token", "unpaired"} {
		t.Run(mutation, func(t *testing.T) {
			var s state
			if err := json.Unmarshal(before, &s); err != nil {
				t.Fatal(err)
			}
			d := s.device(f.d["id"].(string))
			switch mutation {
			case "profile-forward":
				s.Profiles[0].Revision++
			case "profile-backward":
				s.Profiles[0].Revision--
			case "policy-forward":
				d.Revision++
			case "policy-backward":
				d.Revision--
			case "unassigned":
				d.ProfileIDs = []string{f.b["id"].(string)}
			case "different-token":
				s.Credentials[d.ID] = credential{Token: digest(randomKey())}
			case "unpaired":
				d.Paired = false
			}
			raw, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.h.db.Exec("UPDATE household SET state=? WHERE id=1", raw); err != nil {
				t.Fatal(err)
			}
			var got obj
			code := 200
			if mutation == "different-token" || mutation == "unpaired" {
				code = 401
			}
			if mutation == "policy-backward" {
				code = 500
			}
			call(t, f.h, f.token, approvalsPath, nil, code, &got)
			if code == 200 && (got["approved"] != false || len(got["assignments"].([]any)) != 0) {
				t.Fatal("mismatched pin remained approved")
			}
		})
	}
}

func TestBindingsPreviewStorageFailureClosed(t *testing.T) {
	for _, failure := range []string{"busy", "canceled", "missing-table", "corrupt-assignments"} {
		t.Run(failure, func(t *testing.T) {
			f := bindingSetup(t, true)
			parentOK(t, f.dir, f.h.key, f.approveArgs()...)
			r := httptest.NewRequest("GET", approvalsPath, nil)
			r.Header.Set("Authorization", "Bearer "+f.token)
			switch failure {
			case "busy":
				db := bindingDB(t, f)
				if _, err := db.Exec("BEGIN EXCLUSIVE"); err != nil {
					t.Fatal(err)
				}
				defer db.Exec("ROLLBACK")
			case "canceled":
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				r = r.WithContext(ctx)
			case "missing-table":
				if _, err := f.h.db.Exec("DROP TABLE uid_approvals"); err != nil {
					t.Fatal(err)
				}
			case "corrupt-assignments":
				if _, err := f.h.db.Exec("UPDATE uid_approvals SET assignments='{' "); err != nil {
					t.Fatal(err)
				}
			}
			w := httptest.NewRecorder()
			f.h.ServeHTTP(w, r)
			if w.Code != 500 {
				t.Fatalf("storage failure returned %d", w.Code)
			}
			requireParentErrorOnly(t, w)
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("approval data may be cached")
			}
		})
	}
}
