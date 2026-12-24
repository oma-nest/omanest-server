package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func start(t *testing.T, dir string) *hub {
	t.Helper()
	h, err := openHub(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.db.Close() })
	return h
}
func call(t *testing.T, h *hub, key, path string, body any, code int, out any) {
	t.Helper()
	method := "GET"
	if body != nil {
		method = "POST"
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, "http://localhost"+path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != code {
		t.Fatalf("%s: got %d want %d", path, w.Code, code)
	}
	if out != nil {
		if err = json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
}
func TestParentBoundary(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	h := start(t, dir)
	if len(h.key) < 40 {
		t.Fatal("weak key")
	}
	call(t, h, "", "/api/state", nil, 401, nil)
	call(t, h, "wrong", "/api/state", nil, 401, nil)
	var data map[string]any
	call(t, h, h.key, "/api/state", nil, 200, &data)
	if data["profiles"] == nil || data["devices"] == nil {
		t.Fatal("expected empty collections")
	}
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}
	if start(t, dir).key != h.key {
		t.Fatal("parent key lost on restart")
	}
}

type obj = map[string]any

func addChild(t *testing.T, h *hub, name string) obj {
	t.Helper()
	var p obj
	call(t, h, h.key, "/api/profiles", obj{"name": name, "dailyMinutes": 60, "layout": "guided", "allowedApps": []string{"drawing"}, "allowedHosts": []string{"school.example"}}, 200, &p)
	if p["id"] == nil {
		t.Fatal("missing child ID")
	}
	return p
}
func addDevice(t *testing.T, h *hub, ids ...string) obj {
	t.Helper()
	var d obj
	call(t, h, h.key, "/api/devices", obj{"name": "Desk", "profileIds": ids}, 200, &d)
	if d["id"] == nil {
		t.Fatal("missing device ID")
	}
	return d
}
func TestHousehold(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	a := addChild(t, h, "A")
	b := addChild(t, h, "B")
	addDevice(t, h, a["id"].(string), b["id"].(string))
	a["paused"] = true
	a["dailyMinutes"] = 25
	call(t, h, h.key, "/api/profiles", a, 200, nil)
	call(t, h, h.key, "/api/profiles", a, 409, nil)
	call(t, h, h.key, "/api/devices", obj{"name": "Missing", "profileIds": []string{"missing"}}, 400, nil)
	b["allowedHosts"] = []string{"https://bad.example/path"}
	call(t, h, h.key, "/api/profiles", b, 400, nil)
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}
	h = start(t, dir)
	var s obj
	call(t, h, h.key, "/api/state", nil, 200, &s)
	pp := s["profiles"].([]any)
	if len(pp) != 2 || pp[0].(obj)["paused"] != true || pp[1].(obj)["paused"] != false || pp[1].(obj)["dailyMinutes"] != float64(60) {
		t.Fatal("profile isolation")
	}
	if s["devices"].([]any)[0].(obj)["revision"] != float64(2) {
		t.Fatal("device did not get latest revision")
	}
}

func TestProfileEditPreservesPause(t *testing.T) {
	for _, field := range []string{"omitted", "null"} {
		t.Run(field, func(t *testing.T) {
			h := start(t, t.TempDir())
			p := addChild(t, h, "A")
			if p["paused"] != false {
				t.Fatal("new profile should default to unpaused")
			}
			p["paused"] = true
			call(t, h, h.key, "/api/profiles", p, 200, &p)
			p["dailyMinutes"] = 30
			delete(p, "paused")
			if field == "null" {
				p["paused"] = nil
			}
			call(t, h, h.key, "/api/profiles", p, 200, nil)
			var s public
			call(t, h, h.key, "/api/state", nil, 200, &s)
			if !s.Profiles[0].Paused || s.Profiles[0].DailyMinutes != 30 {
				t.Fatal("editing the allowance should preserve the pause")
			}
		})
	}
}

func TestEnrollmentAndSync(t *testing.T) {
	h := start(t, t.TempDir())
	a := addChild(t, h, "A")
	b := addChild(t, h, "B")
	d := addDevice(t, h, a["id"].(string))
	addDevice(t, h, b["id"].(string))
	invite := func() obj {
		var i obj
		call(t, h, h.key, "/api/invite", obj{"id": d["id"]}, 200, &i)
		return obj{"invite": i["invite"]}
	}
	i := invite()
	future := time.Now().Add(11 * time.Minute)
	h.now = func() time.Time { return future }
	call(t, h, "", "/api/enroll", i, 401, nil)
	i = invite()
	var auth obj
	call(t, h, "", "/api/enroll", i, 200, &auth)
	call(t, h, "", "/api/enroll", i, 401, nil)
	k := auth["token"].(string)
	call(t, h, k, "/api/state", nil, 401, nil)
	call(t, h, h.key, "/api/policy", nil, 401, nil)
	for _, paused := range []bool{true, false} {
		a["paused"] = paused
		call(t, h, h.key, "/api/profiles", a, 200, &a)
	}
	var p obj
	call(t, h, k, "/api/policy", nil, 200, &p)
	pp := p["profiles"].([]any)
	if len(pp) != 1 || pp[0].(obj)["id"] != a["id"] || pp[0].(obj)["paused"] != false || p["revision"] != float64(3) || p["deviceId"] != d["id"] {
		t.Fatal("wrong assignment or stale state")
	}
	call(t, h, k, "/api/ack", obj{"revision": 1}, 409, nil)
	call(t, h, k, "/api/ack", obj{"revision": 3}, 200, nil)
	var state obj
	call(t, h, h.key, "/api/state", nil, 200, &state)
	if state["credentials"] != nil || state["devices"].([]any)[0].(obj)["applied"] != float64(3) {
		t.Fatal("invalid public state")
	}
	call(t, h, h.key, "/api/revoke", obj{"id": d["id"]}, 200, nil)
	call(t, h, k, "/api/policy", nil, 401, nil)
}

func TestDashboard(t *testing.T) {
	h := start(t, t.TempDir())
	for _, path := range []string{"/", "/app.js", "/style.css", "/omanest.svg", "/healthz"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+path, nil))
		if w.Code != 200 || w.Body.Len() == 0 || bytes.Contains(w.Body.Bytes(), []byte(h.key)) {
			t.Fatalf("bad response for %s: %d", path, w.Code)
		}
	}
	call(t, h, "", "/hub.db", nil, 401, nil)
}
