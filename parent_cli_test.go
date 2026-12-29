package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func parentInput(t *testing.T, dir, input string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestHubCLI$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), "OMANEST_CLI_TEST=1", "OMANEST_DATA="+dir)
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func TestParentLoginLogout(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	key := h.key
	var preview obj
	call(t, h, key, "/api/state", nil, 200, &preview)
	if preview["timeZone"] != "" {
		t.Fatal("preview must be unclaimed")
	}
	checkParentRoutes(t, h, "unclaimed", key, true)
	parentDenied(t, dir, key+"\n", "login")
	code := parentOK(t, dir, "", "setup-code")
	checkParentRoutes(t, h, "setup-pending", key, true)
	parentOK(t, dir, code+"\n", "claim", "UTC")
	checkParentRoutes(t, h, "claimed-before-login", key, false)
	for _, bad := range []string{"", "wrong", randomKey(), code, key + "\nextra"} {
		parentDenied(t, dir, bad+"\n", "login")
	}
	token := parentOK(t, dir, key+"\n", "login")
	if len(token) != 43 || token == key || token == code {
		t.Fatal("login must issue an independent session")
	}
	var stored string
	var expires int64
	if err := h.db.QueryRow("SELECT session_digest, session_expires FROM parent_access WHERE id=1").Scan(&stored, &expires); err != nil {
		t.Fatal(err)
	}
	if stored != digest(token) || expires <= time.Now().Unix() || expires > time.Now().Add(8*time.Hour).Unix() {
		t.Fatal("expected a digested, time-bounded session")
	}
	checkParentRoutes(t, h, "active-session", token, true)
	checkParentRoutes(t, h, "claimed-key", key, false)
	call(t, h, token, "/api/policy", nil, 401, nil)
	call(t, h, token, "/api/ack", obj{"revision": 1}, 401, nil)
	parentDenied(t, dir, token+"\n", "login")
	h.db.Close()
	h = start(t, dir)
	checkParentRoutes(t, h, "restarted-session", token, true)
	checkParentRoutes(t, h, "restarted-key", key, false)
	// One active session: replacement invalidates the previous bearer.
	next := parentOK(t, dir, key+"\n", "login")
	checkParentRoutes(t, h, "replaced-session", token, false)
	checkParentRoutes(t, h, "replacement-session", next, true)
	checkParentRoutes(t, h, "replacement-key", key, false)
	parentDenied(t, dir, key+"\n", "logout")
	parentDenied(t, dir, token+"\n", "logout")
	parentDenied(t, dir, randomKey()+"\n", "logout")
	call(t, h, next, "/api/state", nil, 200, nil)
	if out := parentOK(t, dir, next+"\n", "logout"); out != "" {
		t.Fatal("logout printed output")
	}
	parentDenied(t, dir, next+"\n", "logout")
	checkParentRoutes(t, h, "logged-out-session", next, false)
	checkParentRoutes(t, h, "logged-out-key", key, false)
	h.db.Close()
	h = start(t, dir)
	checkParentRoutes(t, h, "logout-restarted-session", next, false)
	checkParentRoutes(t, h, "logout-restarted-key", key, false)
	if got := parentOK(t, dir, "", "key"); got != key {
		t.Fatal("local key retrieval must preserve the login secret")
	}
	last := parentOK(t, dir, key+"\n", "login")
	if err := h.db.QueryRow("SELECT session_expires FROM parent_access WHERE id=1").Scan(&expires); err != nil {
		t.Fatal(err)
	}
	h.now = func() time.Time { return time.Unix(expires-1, 0) }
	checkParentRoutes(t, h, "before-expiry", last, true)
	h.now = func() time.Time { return time.Unix(expires, 0) }
	checkParentRoutes(t, h, "at-expiry", last, false)
	checkParentRoutes(t, h, "expired-key", key, false)
}

func TestParentDeviceCredentialDenied(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	p := addChild(t, h, "Synthetic A")
	d := addDevice(t, h, p["id"].(string))
	var invitation, auth obj
	call(t, h, h.key, "/api/invite", obj{"id": d["id"]}, 200, &invitation)
	call(t, h, "", "/api/enroll", obj{"invite": invitation["invite"]}, 200, &auth)
	token := auth["token"].(string)
	code := parentOK(t, dir, "", "setup-code")
	for _, credential := range []string{token, invitation["invite"].(string), h.key} {
		parentDenied(t, dir, credential+"\n", "claim", "UTC")
	}
	parentOK(t, dir, code+"\n", "claim", "UTC")
	session := parentOK(t, dir, h.key+"\n", "login")
	for _, credential := range []string{token, invitation["invite"].(string), code} {
		parentDenied(t, dir, credential+"\n", "login")
		parentDenied(t, dir, credential+"\n", "logout")
		checkParentRoutes(t, h, "wrong-credential", credential, false)
		for _, path := range []string{"/api/claim", "/api/login", "/api/logout"} {
			call(t, h, credential, path, obj{}, 403, nil)
		}
	}
	call(t, h, session, "/api/state", nil, 200, nil)
	call(t, h, token, "/api/policy", nil, 200, nil)
}

func parentOK(t *testing.T, dir, input string, args ...string) string {
	t.Helper()
	out, stderr, err := parentInput(t, dir, input, args...)
	if err != nil || stderr != "" {
		t.Fatalf("parent command %s failed or logged output", args[0])
	}
	return strings.TrimSuffix(out, "\n")
}

func parentDenied(t *testing.T, dir, input string, args ...string) {
	t.Helper()
	out, stderr, err := parentInput(t, dir, input, args...)
	if err == nil || out != "" || stderr == "" {
		t.Fatalf("parent command %s must fail without stdout", args[0])
	}
	if secret := strings.TrimSpace(input); secret != "" && strings.Contains(stderr, secret) {
		t.Fatal("credential leaked to stderr")
	}
}

func TestParentInvalidInputDoesNotCreateDatabase(t *testing.T) {
	for _, args := range [][]string{{"claim", "UTC"}, {"login"}, {"logout"}} {
		dir := filepath.Join(t.TempDir(), "absent")
		parentDenied(t, dir, "synthetic-invalid-secret\n", args...)
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("invalid secret initialized storage before validation")
		}
	}
}

func TestParentClaimValidation(t *testing.T) {
	for _, zone := range []string{"", "Local", "Unknown/Zone", "../UTC", "/etc/localtime", " America/New_York", "UTC\n"} {
		t.Run(zone, func(t *testing.T) {
			dir := t.TempDir()
			code := parentOK(t, dir, "", "setup-code")
			parentDenied(t, dir, code+"\n", "claim", zone)
			// Invalid input must not consume the one-time code.
			parentOK(t, dir, code+"\n", "claim", "UTC")
		})
	}
	dir := t.TempDir()
	code := parentOK(t, dir, "", "setup-code")
	parentDenied(t, dir, code+"\n", "claim")
	for _, input := range []string{"", "wrong", strings.Repeat("x", 43), code + "\nextra", strings.Repeat("x", 4096)} {
		parentDenied(t, dir, input, "claim", "UTC")
	}
	parentOK(t, dir, code+"\n", "claim", "UTC")
	parentDenied(t, dir, code+"\n", "claim", "Europe/London")
	parentDenied(t, dir, "", "setup-code")
	h := start(t, dir)
	var s obj
	session := parentOK(t, dir, h.key+"\n", "login")
	call(t, h, session, "/api/state", nil, 200, &s)
	if s["timeZone"] != "UTC" {
		t.Fatal("replay changed time zone")
	}
}

func TestParentSetupReplacementExpiryAndDigest(t *testing.T) {
	dir := t.TempDir()
	first := parentOK(t, dir, "", "setup-code")
	second := parentOK(t, dir, "", "setup-code")
	parentDenied(t, dir, first+"\n", "claim", "UTC")
	h := start(t, dir)
	var stored string
	if err := h.db.QueryRow("SELECT setup_digest FROM parent_access WHERE id=1").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != digest(second) {
		t.Fatal("setup code must be stored only as a digest")
	}
	if _, err := h.db.Exec("UPDATE parent_access SET setup_expires=1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	parentDenied(t, dir, second+"\n", "claim", "UTC")
	third := parentOK(t, dir, "", "setup-code")
	parentOK(t, dir, third+"\n", "claim", "UTC")
	if err := h.db.QueryRow("SELECT setup_digest FROM parent_access WHERE id=1").Scan(&stored); err != nil || stored != "" {
		t.Fatal("claim did not consume code")
	}
}

func TestParentClaimPreservesLegacyDatabase(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	a := addChild(t, h, "Synthetic A")
	b := addChild(t, h, "Synthetic B")
	d := addDevice(t, h, a["id"].(string))
	addDevice(t, h, b["id"].(string))
	var invitation, auth obj
	call(t, h, h.key, "/api/invite", obj{"id": d["id"]}, 200, &invitation)
	call(t, h, "", "/api/enroll", obj{"invite": invitation["invite"]}, 200, &auth)
	a["paused"] = true
	call(t, h, h.key, "/api/profiles", a, 200, nil)
	// Simulate the pre-claim schema, preserving its exact stored JSON bytes.
	if _, err := h.db.Exec("DROP TABLE IF EXISTS parent_access"); err != nil {
		t.Fatal(err)
	}
	var before []byte
	if err := h.db.QueryRow("SELECT state FROM household WHERE id=1").Scan(&before); err != nil {
		t.Fatal(err)
	}
	key := h.key
	h.db.Close()
	code := parentOK(t, dir, "", "setup-code")
	if len(code) != 43 || code == key {
		t.Fatal("expected independent setup code")
	}
	if out := parentOK(t, dir, code+"\n", "claim", "America/New_York"); out != "" {
		t.Fatal("claim should not print credentials or household data")
	}
	h = start(t, dir)
	var after []byte
	if err := h.db.QueryRow("SELECT state FROM household WHERE id=1").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if key != h.key || !bytes.Equal(before, after) {
		t.Fatal("claim changed legacy key or household bytes")
	}
	var s obj
	checkParentRoutes(t, h, "migrated-key", key, false)
	session := parentOK(t, dir, key+"\n", "login")
	call(t, h, session, "/api/state", nil, 200, &s)
	if s["timeZone"] != "America/New_York" || len(s["profiles"].([]any)) != 2 {
		t.Fatal("claim state did not survive restart")
	}
	encoded, _ := json.Marshal(s)
	for _, secret := range []string{key, code, auth["token"].(string), invitation["invite"].(string)} {
		if bytes.Contains(encoded, []byte(secret)) {
			t.Fatal("public state leaked credential")
		}
	}
	var policy obj
	call(t, h, auth["token"].(string), "/api/policy", nil, 200, &policy)
	if len(policy["profiles"].([]any)) != 1 || policy["profiles"].([]any)[0].(obj)["id"] != a["id"] {
		t.Fatal("claim migration broke sibling isolation")
	}
	call(t, h, auth["token"].(string), "/api/ack", obj{"revision": 1}, 409, nil)
}

// CLI-only means even a loopback peer cannot use these HTTP routes. Host and
// forwarding headers never establish a local administrative identity.
func TestParentHTTPDisabled(t *testing.T) {
	h := start(t, t.TempDir())
	for _, peer := range []string{"127.0.0.1:1234", "[::1]:1234", "192.0.2.1:1234", "172.18.0.1:1234", "malformed"} {
		for _, path := range []string{"/api/claim", "/api/login", "/api/logout"} {
			for _, key := range []string{"", "wrong", h.key} {
				r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(`{}`))
				r.RemoteAddr = peer
				r.Header.Set("Authorization", "Bearer "+key)
				r.Header.Set("X-Forwarded-For", "127.0.0.1")
				r.Header.Set("Forwarded", "for=127.0.0.1;host=localhost")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != 403 {
					t.Fatalf("%s peer %s: got %d, want 403", path, peer, w.Code)
				}
			}
		}
	}
}
