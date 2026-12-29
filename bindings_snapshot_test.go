package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// Wrap only the test connection. Next has stepped SQLite's household SELECT,
// establishing the real read snapshot, before the independent writer runs.
// No sleeps, production hooks, or replacement SQL are involved.
type approvalSnapshotConnector struct {
	path      string
	afterRead func()
}

func (c approvalSnapshotConnector) Driver() driver.Driver { return &sqlite.Driver{} }
func (c approvalSnapshotConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.path)
	if err != nil {
		return nil, err
	}
	return &approvalSnapshotConn{Conn: conn, afterRead: c.afterRead}, nil
}

type approvalSnapshotConn struct {
	driver.Conn
	afterRead func()
}

func (c *approvalSnapshotConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	if query == `SELECT state,time_zone FROM household JOIN parent_access USING(id) WHERE id=1` {
		return &approvalSnapshotRows{Rows: rows, afterRead: c.afterRead}, nil
	}
	return rows, nil
}

type approvalSnapshotRows struct {
	driver.Rows
	afterRead func()
}

func (r *approvalSnapshotRows) Next(values []driver.Value) error {
	err := r.Rows.Next(values)
	if err == nil && r.afterRead != nil {
		fn := r.afterRead
		r.afterRead = nil
		fn()
	}
	return err
}

func TestBindingsGETOverlappingDeviceTransition(t *testing.T) {
	for _, transition := range []string{"revoke", "replace-token"} {
		t.Run(transition, func(t *testing.T) {
			f := bindingSetup(t, true)
			if _, err := f.h.db.Exec("PRAGMA journal_mode=WAL"); err != nil {
				t.Fatal(err)
			}
			parentOK(t, f.dir, f.h.key, f.approveArgs()...)
			parentOK(t, f.dir, f.h.key, "bindings-approve", f.sibling["id"].(string), "1", "0", "1004", f.b["id"].(string), "1")
			want := inspectBindings(t, f, f.d["id"].(string))
			siblingWant := inspectBindings(t, f, f.sibling["id"].(string))
			other := start(t, f.dir)
			calls := 0
			var replacement string
			db := sql.OpenDB(approvalSnapshotConnector{path: filepath.Join(f.dir, "hub.db"), afterRead: func() {
				calls++
				call(t, other, f.session, "/api/revoke", obj{"id": f.d["id"]}, 200, nil)
				if transition == "replace-token" {
					var invite, auth obj
					call(t, other, f.session, "/api/invite", obj{"id": f.d["id"]}, 200, &invite)
					call(t, other, "", "/api/enroll", obj{"invite": invite["invite"]}, 200, &auth)
					replacement = auth["token"].(string)
				}
				// Both the token transition and tombstone have committed before
				// GET reads uid_approvals. A mixed snapshot would lose the old set.
				if inspectBindings(t, f, f.d["id"].(string))["approved"] != false {
					t.Fatal("transition did not commit")
				}
			}})
			db.SetMaxOpenConns(1)
			defer db.Close()
			reader := &hub{db: db, key: f.h.key, now: time.Now}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r := httptest.NewRequest("GET", approvalsPath, nil).WithContext(ctx)
			r.Header.Set("Authorization", "Bearer "+f.token)
			w := httptest.NewRecorder()
			reader.ServeHTTP(w, r)
			var got obj
			if calls != 1 || w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
				t.Fatal("overlapping GET must return exactly its authorized pre-transition device snapshot")
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("response may be cached")
			}
			// Every later request reauthenticates. Replaced credentials do not
			// inherit approvals, and the sibling's complete set stays independent.
			r = httptest.NewRequest("GET", approvalsPath, nil)
			r.Header.Set("Authorization", "Bearer "+f.token)
			w = httptest.NewRecorder()
			f.h.ServeHTTP(w, r)
			if w.Code != 401 {
				t.Fatal("later GET accepted revoked token")
			}
			requireParentErrorOnly(t, w)
			if replacement != "" {
				call(t, f.h, replacement, approvalsPath, nil, 200, &got)
				if got["deviceId"] != f.d["id"] || got["approved"] != false || got["approvalRevision"] != float64(2) || len(got["assignments"].([]any)) != 0 {
					t.Fatal("replacement token inherited old or sibling approvals")
				}
			}
			call(t, f.h, f.siblingToken, approvalsPath, nil, 200, &got)
			if !reflect.DeepEqual(got, siblingWant) {
				t.Fatal("sibling snapshot changed or leaked")
			}
		})
	}
}
