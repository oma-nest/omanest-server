package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// runParentCLI opens its own database connection, just like an independent CLI.
func localParent(t *testing.T, dir, input string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := runParentCLI(dir, args, strings.NewReader(input), &out); err != nil {
		t.Fatalf("local %s failed", args[0])
	}
	return strings.TrimSpace(out.String())
}

func householdBytes(t *testing.T, h *hub) []byte {
	t.Helper()
	var raw []byte
	if err := h.db.QueryRow("SELECT state FROM household WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func awaitParent(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("parent request synchronization timed out")
	}
}

type pausedParentBody struct {
	io.Reader
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *pausedParentBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.entered); <-b.release })
	return b.Reader.Read(p)
}

func TestParentPOSTRejectsTransitionDuringBody(t *testing.T) {
	for _, journal := range []string{"DELETE", "WAL"} {
		for _, transition := range []string{"claim", "logout", "replacement"} {
			for _, path := range []string{"/api/profiles", "/api/devices", "/api/invite", "/api/revoke"} {
				t.Run(journal+"/"+transition+path, func(t *testing.T) {
					dir := t.TempDir()
					h := start(t, dir)
					if _, err := h.db.Exec("PRAGMA journal_mode=" + journal); err != nil {
						t.Fatal(err)
					}
					p := addChild(t, h, "Synthetic A")
					d := addDevice(t, h, p["id"].(string))
					var invitation obj
					call(t, h, h.key, "/api/invite", obj{"id": d["id"]}, 200, &invitation)
					code := localParent(t, dir, "", "setup-code")
					bearer := h.key
					if transition != "claim" {
						localParent(t, dir, code, "claim", "UTC")
						bearer = localParent(t, dir, h.key, "login")
					}
					body := obj{"id": d["id"]}
					if path == "/api/profiles" {
						p["paused"] = true
						body = p
					} else if path == "/api/devices" {
						body = obj{"name": "Synthetic second device", "profileIds": []string{p["id"].(string)}}
					}
					before := householdBytes(t, h)
					encoded, err := json.Marshal(body)
					if err != nil {
						t.Fatal(err)
					}
					blocked := &pausedParentBody{Reader: bytes.NewReader(encoded), entered: make(chan struct{}), release: make(chan struct{})}
					var release sync.Once
					defer release.Do(func() { close(blocked.release) })
					r := httptest.NewRequest("POST", path, blocked)
					r.Header.Set("Authorization", "Bearer "+bearer)
					w := httptest.NewRecorder()
					done := make(chan struct{})
					go func() { h.ServeHTTP(w, r); close(done) }()
					awaitParent(t, blocked.entered)
					switch transition {
					case "claim":
						localParent(t, dir, code, "claim", "UTC")
					case "logout":
						localParent(t, dir, bearer, "logout")
					case "replacement":
						localParent(t, dir, h.key, "login")
					}
					// The independent CLI has returned only after its write committed.
					release.Do(func() { close(blocked.release) })
					awaitParent(t, done)
					if w.Code != 401 {
						t.Errorf("stale bearer POST returned %d, want 401", w.Code)
					}
					if !bytes.Equal(before, householdBytes(t, h)) {
						t.Error("stale bearer mutated household after committed transition")
					}
				})
			}
		}
	}
}

func TestParentPOSTStorageFailureClosed(t *testing.T) {
	for _, failure := range []string{"busy-writer", "write-failure", "busy-commit", "stale-WAL-snapshot"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			h := start(t, dir)
			if failure == "stale-WAL-snapshot" {
				if _, err := h.db.Exec("PRAGMA journal_mode=WAL"); err != nil {
					t.Fatal(err)
				}
			}
			p := addChild(t, h, "Synthetic A")
			d := addDevice(t, h, p["id"].(string))
			code := localParent(t, dir, "", "setup-code")
			localParent(t, dir, code, "claim", "UTC")
			bearer := localParent(t, dir, h.key, "login")
			before := householdBytes(t, h)
			other, err := sql.Open("sqlite", filepath.Join(dir, "hub.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			if failure == "write-failure" {
				if _, err := other.Exec("CREATE TRIGGER reject_write BEFORE UPDATE ON household BEGIN SELECT RAISE(ABORT, 'test write failure'); END"); err != nil {
					t.Fatal(err)
				}
			} else if failure != "stale-WAL-snapshot" {
				tx, err := other.Begin()
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if failure == "busy-writer" {
					_, err = tx.Exec("UPDATE parent_access SET session_expires=session_expires WHERE id=1")
				} else {
					var raw []byte
					err = tx.QueryRow("SELECT state FROM household WHERE id=1").Scan(&raw)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if failure == "stale-WAL-snapshot" {
				calls := 0
				h.now = func() time.Time {
					calls++
					if calls == 2 {
						// Commit through a separate connection after the HTTP auth
						// SELECT, while its read snapshot is still in use.
						localParent(t, dir, h.key, "login")
					}
					return time.Now()
				}
			}
			call(t, h, bearer, "/api/invite", obj{"id": d["id"]}, 500, nil)
			if !bytes.Equal(before, householdBytes(t, h)) {
				t.Fatal("storage failure committed a parent mutation")
			}
		})
	}
}
