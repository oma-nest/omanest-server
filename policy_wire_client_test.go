package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// Explicit cross-worktree opt-in: runs a caller-built client against this exact
// Hub handler, not a copied response fixture. Never logs credentials or state.
func TestWebsiteModeClientIntegration(t *testing.T) {
	bin := os.Getenv("OMANEST_238_CLIENT_BIN")
	if bin == "" {
		t.Skip("set OMANEST_238_CLIENT_BIN to the locally built companion CLI")
	}
	if !filepath.IsAbs(bin) {
		t.Fatal("client binary must be an absolute path")
	}
	h := start(t, t.TempDir())
	a := addChild(t, h, "Fiction A")
	b := addChild(t, h, "Fiction B")
	d := addDevice(t, h, a["id"].(string), b["id"].(string))
	sibling := addDevice(t, h, b["id"].(string))
	var invite, siblingInvite, siblingAuth obj
	call(t, h, h.key, "/api/invite", obj{"id": d["id"]}, 200, &invite)
	call(t, h, h.key, "/api/invite", obj{"id": sibling["id"]}, 200, &siblingInvite)
	call(t, h, "", "/api/enroll", obj{"invite": siblingInvite["invite"]}, 200, &siblingAuth)
	siblingToken := siblingAuth["token"].(string)
	var siblingBefore obj
	call(t, h, siblingToken, "/api/policy?format=website-mode-v1", nil, 200, &siblingBefore)

	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "client")
	cli := func(secret string, success bool, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		for _, entry := range os.Environ() {
			// Override only this child's state location through cmd.Env below.
			if strings.HasPrefix(entry, "OMANEST_STATE_DIR=") {
				continue
			}
			cmd.Env = append(cmd.Env, entry)
		}
		cmd.Env = append(cmd.Env, "OMANEST_STATE_DIR="+dir)
		cmd.Stdin = bytes.NewBufferString(secret)
		output, err := cmd.CombinedOutput()
		if bytes.Contains(output, []byte(h.key)) || (secret != "" && bytes.Contains(output, []byte(secret))) {
			t.Fatal("client exposed a synthetic credential")
		}
		if (err == nil) != success {
			t.Fatalf("client %s: unexpected success=%v (output withheld)", args[0], err == nil)
		}
	}
	cached := func() obj {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		var state obj
		if json.Unmarshal(raw, &state) != nil || len(state) != 4 {
			t.Fatal("changed state schema")
		}
		return state["policy"].(map[string]any)
	}
	cli(invite["invite"].(string), true, "enroll", "--port", origin.Port())
	original := cached()
	cli("", true, "sync")
	// No polling between these edits: reconnect must fetch only the latest state.
	for _, paused := range []bool{true, false} {
		a["paused"] = paused
		a["allowedHosts"] = []string{}
		call(t, h, h.key, "/api/profiles", a, 200, &a)
	}
	cli("", true, "sync-website-mode")
	latest := cached()
	var wire obj
	// The saved credential is private test plumbing, never emitted.
	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Credential struct {
			Token string `json:"token"`
		} `json:"credential"`
	}
	if json.Unmarshal(raw, &state) != nil {
		t.Fatal("invalid state")
	}
	call(t, h, state.Credential.Token, "/api/policy?format=website-mode-v1", nil, 200, &wire)
	if !reflect.DeepEqual(wire["policy"], latest) {
		t.Fatal("client cache differs from actual negotiated policy")
	}
	profiles := latest["profiles"].([]any)
	if latest["schemaVersion"] != float64(1) || latest["revision"] != float64(3) || latest["deviceId"] != d["id"] || len(profiles) != 2 {
		t.Fatal("wrong latest policy")
	}
	first := profiles[0].(map[string]any)
	if first["paused"] != false || len(first["allowedHosts"].([]any)) != 0 || !reflect.DeepEqual(profiles[1], original["profiles"].([]any)[1]) {
		t.Fatal("rules or sibling profile changed")
	}
	// Reopening the unchanged schema-1 cache and repeating the same revision works.
	cli("", true, "status")
	cli("", true, "sync-website-mode")
	var siblingAfter obj
	call(t, h, siblingToken, "/api/policy?format=website-mode-v1", nil, 200, &siblingAfter)
	if !reflect.DeepEqual(siblingBefore, siblingAfter) {
		t.Fatal("sibling device changed")
	}
	var publicState public
	call(t, h, h.key, "/api/state", nil, 200, &publicState)
	for _, device := range publicState.Devices {
		if device.Applied != 0 {
			t.Fatal("client sent an applied acknowledgement")
		}
	}
	call(t, h, h.key, "/api/revoke", obj{"id": d["id"]}, 200, nil)
	cli("", false, "sync-website-mode")
	if _, err := os.Stat(filepath.Join(dir, "state.json")); !os.IsNotExist(err) {
		t.Fatal("denial did not clear enrollment")
	}
	mu.Lock()
	defer mu.Unlock()
	expected := []string{"POST /api/enroll", "GET /api/policy", "GET /api/policy", "GET /api/policy?format=website-mode-v1", "GET /api/policy?format=website-mode-v1", "GET /api/policy?format=website-mode-v1"}
	if !reflect.DeepEqual(requests, expected) {
		t.Fatal("unexpected client route, downgrade or ACK")
	}
}
