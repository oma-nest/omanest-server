package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func requireParentErrorOnly(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body) != 1 || body["error"] == nil {
		t.Error("rejected parent request must return only an error, without household data")
	}
}

func TestParentGETRejectsTransitionDuringBody(t *testing.T) {
	for _, journal := range []string{"DELETE", "WAL"} {
		for _, transition := range []string{"claim", "logout", "replacement"} {
			t.Run(journal+"/"+transition, func(t *testing.T) {
				dir := t.TempDir()
				h := start(t, dir)
				if _, err := h.db.Exec("PRAGMA journal_mode=" + journal); err != nil {
					t.Fatal(err)
				}
				addChild(t, h, "Synthetic private profile")
				code := localParent(t, dir, "", "setup-code")
				bearer := h.key
				if transition != "claim" {
					localParent(t, dir, code, "claim", "UTC")
					bearer = localParent(t, dir, h.key, "login")
				}
				blocked := &pausedParentBody{Reader: strings.NewReader(""), entered: make(chan struct{}), release: make(chan struct{})}
				var release sync.Once
				defer release.Do(func() { close(blocked.release) })
				r := httptest.NewRequest("GET", "/api/state", blocked)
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
				// The CLI's independent connection has committed before GET resumes.
				release.Do(func() { close(blocked.release) })
				awaitParent(t, done)
				if w.Code != 401 {
					t.Errorf("stale bearer GET returned %d, want 401", w.Code)
				}
				requireParentErrorOnly(t, w)
			})
		}
	}
}

func TestParentGETSharedSnapshot(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	if _, err := h.db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		t.Fatal(err)
	}
	addChild(t, h, "Synthetic snapshot profile")
	code := localParent(t, dir, "", "setup-code")
	localParent(t, dir, code, "claim", "UTC")
	bearer := localParent(t, dir, h.key, "login")
	other, err := sql.Open("sqlite", filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	calls := 0
	h.now = func() time.Time {
		calls++
		if calls == 2 {
			// The authorization SELECT has established GET's snapshot. WAL
			// allows a writer to commit while that snapshot remains readable.
			tx, err := other.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, err := tx.Exec(`UPDATE household SET state='{"profiles":[],"devices":[]}' WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(`UPDATE parent_access SET time_zone='America/New_York', session_digest='', session_expires=0 WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
		return time.Now()
	}
	// A deadline also catches queries accidentally sent to h.db while the
	// transaction holds its sole connection.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := httptest.NewRequest("GET", "/api/state", nil).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+bearer)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var got struct {
		public
		TimeZone string `json:"timeZone"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.TimeZone != "UTC" || len(got.Profiles) != 1 || got.Profiles[0].Name != "Synthetic snapshot profile" {
		t.Error("GET did not return the household and time zone from its authorized snapshot")
	}
	if calls != 2 {
		t.Fatalf("GET performed %d authorization checks, want 2", calls)
	}
	call(t, h, bearer, "/api/state", nil, 401, nil)
}

func TestParentGETStorageFailureClosed(t *testing.T) {
	for _, failure := range []string{"busy-reader", "cancel-before-transaction", "cancel-after-authorization"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			h := start(t, dir)
			addChild(t, h, "Synthetic private profile")
			code := localParent(t, dir, "", "setup-code")
			localParent(t, dir, code, "claim", "UTC")
			bearer := localParent(t, dir, h.key, "login")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			other, err := sql.Open("sqlite", filepath.Join(dir, "hub.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			calls := 0
			h.now = func() time.Time {
				calls++
				if calls == 1 && failure == "busy-reader" {
					if _, err := other.Exec("BEGIN EXCLUSIVE"); err != nil {
						t.Fatal(err)
					}
				} else if (calls == 1 && failure == "cancel-before-transaction") || (calls == 2 && failure == "cancel-after-authorization") {
					cancel()
				}
				return time.Now()
			}
			defer other.Exec("ROLLBACK")
			r := httptest.NewRequest("GET", "/api/state", nil).WithContext(ctx)
			r.Header.Set("Authorization", "Bearer "+bearer)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 401 && w.Code != 500 {
				t.Errorf("failed GET returned %d, want 401 or 500", w.Code)
			}
			requireParentErrorOnly(t, w)
			if failure == "cancel-after-authorization" && calls != 2 {
				t.Error("GET never reached transactional authorization")
			}
		})
	}
}
