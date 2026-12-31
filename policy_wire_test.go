package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestWebsiteModePreservesLegacySerialization(t *testing.T) {
	d := &device{ID: "fictional-device", Revision: 3}
	profiles := []profile{}
	w := httptest.NewRecorder()
	replyPolicy(w, httptest.NewRequest("GET", "/api/policy", nil), d, profiles)
	old := httptest.NewRecorder()
	reply(old, 200, map[string]any{"schemaVersion": 1, "deviceId": d.ID, "revision": d.Revision, "profiles": profiles})
	if !bytes.Equal(w.Body.Bytes(), old.Body.Bytes()) || !reflect.DeepEqual(w.Header(), old.Header()) {
		t.Fatal("unversioned response changed from original handler serialization")
	}
}

// The envelope names existing approved-only semantics; it is not a new rule
// store or permission to interpret allowedHosts as a blocklist.
func TestWebsiteModeWireCompatibility(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	a := addChild(t, h, "Fiction A")
	b := addChild(t, h, "Fiction B")
	d := addDevice(t, h, a["id"].(string))
	sibling := addDevice(t, h, b["id"].(string))
	enroll := func(d obj) string {
		var invitation, auth obj
		call(t, h, h.key, "/api/invite", obj{"id": d["id"]}, 200, &invitation)
		call(t, h, "", "/api/enroll", obj{"invite": invitation["invite"]}, 200, &auth)
		return auth["token"].(string)
	}
	token, siblingToken := enroll(d), enroll(sibling)
	readState := func() []byte {
		var raw []byte
		if err := h.db.QueryRow(`SELECT state FROM household WHERE id=1`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := readState()
	var legacy, envelope obj
	call(t, h, token, "/api/policy", nil, 200, &legacy)
	call(t, h, token, "/api/policy?format=website-mode-v1", nil, 200, &envelope)
	if envelope["wireVersion"] != float64(1) || envelope["websiteMode"] != "approved-only" || !reflect.DeepEqual(envelope["policy"], legacy) {
		t.Fatal("expected versioned approved-only envelope around unchanged schema-1 policy")
	}
	if !bytes.Equal(before, readState()) {
		t.Fatal("read rewrote stored household")
	}
	a["websiteMode"] = "blocked-sites"
	call(t, h, h.key, "/api/profiles", a, 400, nil)
	delete(a, "websiteMode")
	if !bytes.Equal(before, readState()) {
		t.Fatal("unsupported mode changed stored household")
	}
	for _, query := range []string{"format=unknown", "format=", "format", "%66ormat=website-mode-v1", "format=website-mode-v1%", "format=website-mode-v1;deviceId=fictional", "format=website-mode-v1&format=website-mode-v1", "format=website-mode-v1&deviceId=" + sibling["id"].(string)} {
		call(t, h, token, "/api/policy?"+query, nil, 400, nil)
	}
	call(t, h, h.key, "/api/policy?format=website-mode-v1", nil, 401, nil)
	var siblingBefore obj
	call(t, h, siblingToken, "/api/policy?format=website-mode-v1", nil, 200, &siblingBefore)
	stale := obj{}
	for k, v := range a {
		stale[k] = v
	}
	for _, paused := range []bool{true, false} {
		a["paused"] = paused
		a["allowedHosts"] = []string{"latest.example"}
		call(t, h, h.key, "/api/profiles", a, 200, &a)
	}
	call(t, h, h.key, "/api/profiles", stale, 409, nil)
	call(t, h, token, "/api/policy?format=website-mode-v1", nil, 200, &envelope)
	policy := envelope["policy"].(map[string]any)
	profiles := policy["profiles"].([]any)
	p := profiles[0].(map[string]any)
	if envelope["wireVersion"] != float64(1) || policy["schemaVersion"] != float64(1) || policy["revision"] != float64(3) || policy["deviceId"] != d["id"] || len(profiles) != 1 || p["id"] != a["id"] || p["paused"] != false || p["revision"] != float64(3) || !reflect.DeepEqual(p["allowedHosts"], []any{"latest.example"}) {
		t.Fatal("envelope did not converge to latest assigned rules independently of wire version")
	}
	call(t, h, token, "/api/ack", obj{"revision": 1}, 409, nil)
	call(t, h, token, "/api/ack", obj{"revision": 3, "deviceId": sibling["id"]}, 409, nil)
	call(t, h, token, "/api/ack", obj{"revision": 3}, 200, nil)
	var siblingAfter obj
	call(t, h, siblingToken, "/api/policy?format=website-mode-v1", nil, 200, &siblingAfter)
	if !reflect.DeepEqual(siblingBefore, siblingAfter) {
		t.Fatal("sibling policy changed")
	}
	var s public
	call(t, h, h.key, "/api/state", nil, 200, &s)
	if s.Devices[0].Applied != 3 || s.Devices[1].Applied != 0 {
		t.Fatal("ack escaped authenticated device scope")
	}
	// A fresh open of the same synthetic database neither migrates nor rewrites it.
	before = readState()
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}
	h = start(t, dir)
	if !bytes.Equal(before, readState()) || !json.Valid(before) {
		t.Fatal("initialization changed existing household bytes")
	}
}
