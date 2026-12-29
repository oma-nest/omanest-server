package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// Exercise the real method for every parent route. Authorized writes use
// invalid input so the route's validation responds without changing state.
func checkParentRoutes(t *testing.T, h *hub, phase, credential string, authorized bool) {
	t.Helper()
	for _, route := range []struct {
		path string
		body any
		code int
	}{
		{"/api/state", nil, 200},
		{"/api/profiles", obj{}, 400},
		{"/api/devices", obj{}, 400},
		{"/api/invite", obj{}, 404},
		{"/api/revoke", obj{}, 404},
	} {
		t.Run(phase+route.path, func(t *testing.T) {
			code := 401
			if authorized {
				code = route.code
			}
			call(t, h, credential, route.path, route.body, code, nil)
		})
	}
}

func TestParentAuthorizationFailsClosed(t *testing.T) {
	for _, broken := range []string{"missing-row", "unavailable-table"} {
		t.Run(broken, func(t *testing.T) {
			h := start(t, t.TempDir())
			query := "DELETE FROM parent_access"
			if broken == "unavailable-table" {
				query = "DROP TABLE parent_access"
			}
			if _, err := h.db.Exec(query); err != nil {
				t.Fatal(err)
			}
			checkParentRoutes(t, h, "unknown-claim-state", h.key, false)
		})
	}
}

// Setup/login must reject network peers even with a valid legacy parent key.
func TestLocalParentRouteBoundary(t *testing.T) {
	h := start(t, t.TempDir())
	for _, path := range []string{"/api/claim", "/api/login", "/api/logout"} {
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(`{}`))
		r.RemoteAddr = "192.0.2.1:1234"
		r.Header.Set("Authorization", "Bearer "+h.key)
		r.Header.Set("X-Forwarded-For", "127.0.0.1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%s accepted non-loopback peer: got %d, want 403", path, w.Code)
		}
	}
}
