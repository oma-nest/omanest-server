package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	_ "time/tzdata" // The scratch image has no system time-zone database.
)

var errParentCommand = errors.New("local parent command failed")

// Additive migration: never rewrite the legacy key or household state blob.
func (h *hub) initParentAccess() error {
	_, err := h.db.Exec(`CREATE TABLE IF NOT EXISTS parent_access (
		id INTEGER PRIMARY KEY CHECK(id=1),
		time_zone TEXT NOT NULL DEFAULT '',
		setup_digest TEXT NOT NULL DEFAULT '',
		setup_expires INTEGER NOT NULL DEFAULT 0,
		session_digest TEXT NOT NULL DEFAULT '',
		session_expires INTEGER NOT NULL DEFAULT 0
	);
	INSERT OR IGNORE INTO parent_access(id) VALUES(1)`)
	return err
}

type parentReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (h *hub) parentAuthorized(ctx context.Context, db parentReader, key string) bool {
	if len(key) != 43 {
		return false
	}
	var zone, stored string
	var expires int64
	if err := db.QueryRowContext(ctx, `SELECT time_zone, session_digest, session_expires FROM parent_access WHERE id=1`).Scan(&zone, &stored, &expires); err != nil {
		return false
	}
	// The legacy HTTP bearer is only for unclaimed preview households. After
	// claim, the preserved key is a local CLI login secret, never a fallback.
	if zone == "" {
		return subtle.ConstantTimeCompare([]byte(key), []byte(h.key)) == 1
	}
	return h.now().Unix() < expires && subtle.ConstantTimeCompare([]byte(digest(key)), []byte(stored)) == 1
}

func validTimeZone(zone string) bool {
	if zone == "" || zone == "Local" || len(zone) > 128 || strings.TrimSpace(zone) != zone {
		return false
	}
	_, err := time.LoadLocation(zone)
	return err == nil
}

// Secrets arrive on stdin, never in arguments or environment variables. Only
// one 32-byte base64url credential, with an optional line ending, is accepted.
func readParentSecret(in io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(in, 46))
	if err != nil {
		return "", errParentCommand
	}
	secret := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	raw, err := base64.RawURLEncoding.Strict().DecodeString(secret)
	if err != nil || len(secret) != 43 || len(raw) != 32 {
		return "", errParentCommand
	}
	return secret, nil
}

func parentUpdated(result sql.Result, err error) error {
	if err != nil {
		return errParentCommand
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return errParentCommand
	}
	return nil
}

func runParentCLI(dir string, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errParentCommand
	}
	switch args[0] {
	case "setup-code", "login", "logout":
		if len(args) != 1 {
			return errParentCommand
		}
	case "claim":
		if len(args) != 2 || !validTimeZone(args[1]) {
			return errParentCommand
		}
	default:
		return errParentCommand
	}
	var secret string
	if args[0] != "setup-code" {
		var err error
		secret, err = readParentSecret(in)
		if err != nil {
			return err
		}
	}
	h, err := openHub(dir)
	if err != nil {
		return errParentCommand
	}
	defer h.db.Close()
	if args[0] == "setup-code" {
		code := randomKey()
		// Conditional writes also serialize independent CLI processes. Issuing a
		// replacement invalidates any previous unused code, without re-claiming.
		if err := parentUpdated(h.db.Exec(`UPDATE parent_access SET setup_digest=?, setup_expires=? WHERE id=1 AND time_zone=''`, digest(code), h.now().Add(10*time.Minute).Unix())); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, code)
		return err
	}
	switch args[0] {
	case "claim":
		return parentUpdated(h.db.Exec(`UPDATE parent_access SET time_zone=?, setup_digest='', setup_expires=0
			WHERE id=1 AND time_zone='' AND setup_digest=? AND setup_expires>?`, args[1], digest(secret), h.now().Unix()))
	case "login":
		if subtle.ConstantTimeCompare([]byte(secret), []byte(h.key)) != 1 {
			return errParentCommand
		}
		token := randomKey()
		if err := parentUpdated(h.db.Exec(`UPDATE parent_access SET session_digest=?, session_expires=? WHERE id=1 AND time_zone<>''`, digest(token), h.now().Add(8*time.Hour).Unix())); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, token)
		return err
	case "logout":
		return parentUpdated(h.db.Exec(`UPDATE parent_access SET session_digest='', session_expires=0
			WHERE id=1 AND session_digest=? AND session_expires>?`, digest(secret), h.now().Unix()))
	}
	return errParentCommand
}
