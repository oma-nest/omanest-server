package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync"
	"testing"
	"time"
)

// All setup and protocol operations go through the real Hub handler. No
// credentials or household rows are injected into SQLite by these tests.
type pairingInvitation struct {
	Invite  string `json:"invite"`
	Expires int64  `json:"expires"`
}

type pairingEnrollment struct {
	DeviceID string `json:"deviceId"`
	Token    string `json:"token"`
}

func pairingDevice(t *testing.T, h *hub) string {
	t.Helper()
	p := addChild(t, h, "Synthetic pairing profile")
	return addDevice(t, h, p["id"].(string))["id"].(string)
}

func pairingInvite(t *testing.T, h *hub, id string) pairingInvitation {
	t.Helper()
	var invite pairingInvitation
	call(t, h, h.key, "/api/invite", obj{"id": id}, 200, &invite)
	if len(invite.Invite) != 43 {
		t.Fatal("missing invitation")
	}
	return invite
}

func pairingEnroll(t *testing.T, h *hub, id string, invite pairingInvitation) string {
	t.Helper()
	var enrolled pairingEnrollment
	call(t, h, "", "/api/enroll", obj{"invite": invite.Invite}, 200, &enrolled)
	if enrolled.DeviceID != id || len(enrolled.Token) != 43 || enrolled.Token == invite.Invite {
		t.Fatal("enrollment must return the invited device and a new bearer")
	}
	return enrolled.Token
}

func pairingDenied(t *testing.T, h *hub, bearer, path string, body any, code int) {
	t.Helper()
	before := householdBytes(t, h)
	var result map[string]json.RawMessage
	call(t, h, bearer, path, body, code, &result)
	if len(result) != 1 || result["error"] == nil {
		t.Fatal("denial must return only an error")
	}
	if !bytes.Equal(before, householdBytes(t, h)) {
		t.Fatal("denied request changed household state")
	}
}

func pairingState(t *testing.T, h *hub, bearer string) state {
	t.Helper()
	var s state
	call(t, h, bearer, "/api/state", nil, 200, &s)
	if s.Credentials != nil {
		t.Fatal("parent response exposed credentials")
	}
	return s
}

func TestPairingInvitationExactExpiry(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset time.Duration
		code   int
	}{
		{"one-nanosecond-before", -time.Nanosecond, 200},
		{"exact-expiry", 0, 401},
		{"one-nanosecond-after", time.Nanosecond, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := start(t, t.TempDir())
			issued := time.Unix(1800000000, 500000000)
			h.now = func() time.Time { return issued }
			id := pairingDevice(t, h)
			invite := pairingInvite(t, h, id)
			if invite.Expires != issued.Add(10*time.Minute).Unix() {
				t.Fatal("expiry must use the existing integer Unix-second wire format")
			}
			h.now = func() time.Time { return time.Unix(invite.Expires, 0).Add(tc.offset) }
			if tc.code == 200 {
				pairingEnroll(t, h, id, invite)
			} else {
				pairingDenied(t, h, "", "/api/enroll", obj{"invite": invite.Invite}, tc.code)
			}
		})
	}
}

func TestPairingReplacedInvitation(t *testing.T) {
	h := start(t, t.TempDir())
	id := pairingDevice(t, h)
	old := pairingInvite(t, h, id)
	next := pairingInvite(t, h, id)
	if old.Invite == next.Invite {
		t.Fatal("replacement must issue a fresh invitation")
	}
	pairingDenied(t, h, "", "/api/enroll", obj{"invite": old.Invite}, 401)
	token := pairingEnroll(t, h, id, next)
	for _, invite := range []pairingInvitation{old, next} {
		pairingDenied(t, h, "", "/api/enroll", obj{"invite": invite.Invite}, 401)
	}
	pairingDenied(t, h, h.key, "/api/invite", obj{"id": id}, 409)
	call(t, h, token, "/api/policy", nil, 200, nil)
}

func TestPairingConcurrentRedemption(t *testing.T) {
	h := start(t, t.TempDir())
	id := pairingDevice(t, h)
	invite := pairingInvite(t, h, id)
	body, err := json.Marshal(obj{"invite": invite.Invite})
	if err != nil {
		t.Fatal("cannot encode synthetic invitation")
	}
	const contenders = 16
	results := make(chan *httptest.ResponseRecorder, contenders)
	gate := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(contenders)
	for range contenders {
		go func() {
			r := httptest.NewRequest("POST", "/api/enroll", bytes.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			ready.Done()
			<-gate
			h.ServeHTTP(w, r)
			results <- w
		}()
	}
	ready.Wait()
	close(gate)
	winners := 0
	var winner pairingEnrollment
	for range contenders {
		w := <-results
		switch w.Code {
		case 200:
			winners++
			if json.Unmarshal(w.Body.Bytes(), &winner) != nil {
				t.Fatal("invalid enrollment response")
			}
		case 401:
			requireParentErrorOnly(t, w)
		default:
			t.Errorf("redemption returned %d, want 200 or 401", w.Code)
		}
	}
	if winners != 1 || winner.DeviceID != id || len(winner.Token) != 43 {
		t.Fatalf("expected exactly one valid enrollment, got %d successes", winners)
	}
	call(t, h, winner.Token, "/api/policy", nil, 200, nil)
	pairingDenied(t, h, "", "/api/enroll", obj{"invite": invite.Invite}, 401)
}

func TestPairingRevocation(t *testing.T) {
	for _, phase := range []string{"before-enrollment", "after-enrollment"} {
		t.Run(phase, func(t *testing.T) {
			h := start(t, t.TempDir())
			id := pairingDevice(t, h)
			sibling := pairingDevice(t, h)
			siblingToken := pairingEnroll(t, h, sibling, pairingInvite(t, h, sibling))
			invite := pairingInvite(t, h, id)
			var token string
			if phase == "after-enrollment" {
				token = pairingEnroll(t, h, id, invite)
				call(t, h, token, "/api/ack", obj{"revision": 1}, 200, nil)
			}
			before := pairingState(t, h, h.key)
			call(t, h, h.key, "/api/revoke", obj{"id": id}, 200, nil)
			after := pairingState(t, h, h.key)
			d := after.device(id)
			if d == nil || d.Paired || d.Applied != 0 || d.LastAck != 0 || !reflect.DeepEqual(before.device(sibling), after.device(sibling)) {
				t.Fatal("revocation must reset only the target device's pairing and ACK state")
			}
			pairingDenied(t, h, "", "/api/enroll", obj{"invite": invite.Invite}, 401)
			if token != "" {
				pairingDenied(t, h, token, "/api/policy", nil, 401)
				pairingDenied(t, h, token, "/api/ack", obj{"revision": 1}, 401)
			}
			replacement := pairingEnroll(t, h, id, pairingInvite(t, h, id))
			if replacement == token {
				t.Fatal("re-enrollment reused a revoked bearer")
			}
			if token != "" {
				pairingDenied(t, h, token, "/api/policy", nil, 401)
			}
			call(t, h, replacement, "/api/policy", nil, 200, nil)
			call(t, h, siblingToken, "/api/policy", nil, 200, nil)
			call(t, h, siblingToken, "/api/ack", obj{"revision": 1}, 200, nil)
		})
	}
}

func TestPairingDeviceBearerScopeAndStaleACK(t *testing.T) {
	h := start(t, t.TempDir())
	var profiles [2]obj
	var ids, tokens [2]string
	for i := range ids {
		profiles[i] = addChild(t, h, "Synthetic scoped profile")
		ids[i] = addDevice(t, h, profiles[i]["id"].(string))["id"].(string)
		tokens[i] = pairingEnroll(t, h, ids[i], pairingInvite(t, h, ids[i]))
	}
	for i := range ids {
		sibling := ids[1-i]
		query := "?deviceId=" + url.QueryEscape(sibling) + "&id=" + url.QueryEscape(sibling)
		var got obj
		// Existing policy/ACK handlers ignore query IDs; characterize that
		// behavior without introducing a new query-validation contract.
		call(t, h, tokens[i], "/api/policy"+query, nil, 200, &got)
		pp, ok := got["profiles"].([]any)
		if !ok || len(got) != 4 || got["schemaVersion"] != float64(1) || got["deviceId"] != ids[i] || got["revision"] != float64(1) || len(pp) != 1 || !reflect.DeepEqual(pp[0], profiles[i]) {
			t.Fatal("policy must preserve schema 1 and return only the bearer's assignments")
		}
		before := pairingState(t, h, h.key)
		call(t, h, tokens[i], "/api/ack"+query, obj{"revision": 1}, 200, nil)
		after := pairingState(t, h, h.key)
		if after.device(ids[i]).Applied != 1 || after.device(ids[i]).LastAck == 0 || !reflect.DeepEqual(before.device(sibling), after.device(sibling)) {
			t.Fatal("ACK affected the supplied sibling instead of only the bearer device")
		}
		for _, field := range []string{"id", "deviceId"} {
			pairingDenied(t, h, tokens[i], "/api/ack", obj{"revision": 1, field: sibling}, 409)
		}
	}
	before := pairingState(t, h, h.key)
	profiles[0]["paused"] = true
	call(t, h, h.key, "/api/profiles", profiles[0], 200, &profiles[0])
	for _, revision := range []int{0, 1, 3} {
		pairingDenied(t, h, tokens[0], "/api/ack", obj{"revision": revision}, 409)
	}
	var current obj
	call(t, h, tokens[0], "/api/policy", nil, 200, &current)
	if current["revision"] != float64(2) {
		t.Fatal("policy did not advance")
	}
	call(t, h, tokens[0], "/api/ack", obj{"revision": 2}, 200, nil)
	after := pairingState(t, h, h.key)
	if after.device(ids[0]).Applied != 2 || !reflect.DeepEqual(before.device(ids[1]), after.device(ids[1])) {
		t.Fatal("current ACK must advance only its authenticated device")
	}
	var siblingPolicy obj
	call(t, h, tokens[1], "/api/policy", nil, 200, &siblingPolicy)
	if siblingPolicy["revision"] != float64(1) || !reflect.DeepEqual(siblingPolicy["profiles"], []any{profiles[1]}) {
		t.Fatal("profile edit changed sibling policy")
	}
}

func TestPairingParentDeviceSeparation(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	id := pairingDevice(t, h)
	invite := pairingInvite(t, h, id)
	token := pairingEnroll(t, h, id, invite)
	for _, phase := range []string{"unclaimed", "claimed"} {
		t.Run(phase, func(t *testing.T) {
			parent := h.key
			if phase == "claimed" {
				code := localParent(t, dir, "", "setup-code")
				localParent(t, dir, code, "claim", "UTC")
				parent = localParent(t, dir, h.key, "login")
			}
			for _, bearer := range []string{"", invite.Invite, token} {
				for _, route := range []struct {
					path string
					body any
				}{
					{"/api/state", nil},
					{"/api/profiles", obj{"name": "Synthetic", "dailyMinutes": 60, "layout": "guided", "allowedApps": []string{}, "allowedHosts": []string{}}},
					{"/api/devices", obj{"name": "Synthetic", "profileIds": []string{}}},
					{"/api/invite", obj{"id": id}},
					{"/api/revoke", obj{"id": id}},
				} {
					pairingDenied(t, h, bearer, route.path, route.body, 401)
				}
			}
			for _, bearer := range []string{"", invite.Invite, h.key, parent} {
				pairingDenied(t, h, bearer, "/api/policy", nil, 401)
				pairingDenied(t, h, bearer, "/api/ack", obj{"revision": 1}, 401)
			}
			// A parent bearer alone cannot stand in for an invitation.
			pairingDenied(t, h, parent, "/api/enroll", obj{}, 401)
			call(t, h, parent, "/api/state", nil, 200, nil)
			call(t, h, token, "/api/policy", nil, 200, nil)
			call(t, h, token, "/api/ack", obj{"revision": 1}, 200, nil)
		})
	}
}
