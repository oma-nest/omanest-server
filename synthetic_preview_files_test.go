//go:build linux || darwin

package main

import (
	"bytes"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// Explicit operator attestation, NOT detection of encryption, snapshot policy,
// swap or core dumps. Default test runs do not write preview plaintext.
func previewTestRoot(t *testing.T) string {
	t.Helper()
	if os.Getenv("OMANEST_239_ENCRYPTED_DISPOSABLE") != "1" || os.Getenv("TMPDIR") == "" {
		t.Skip("requires explicit encrypted disposable TMPDIR attestation; synthetic data only")
	}
	base := os.Getenv("TMPDIR")
	if err := previewPrivate(base, true); err != nil {
		t.Fatal("private encrypted test base required")
	}
	root, err := os.MkdirTemp(base, "synthetic239-")
	if err != nil {
		t.Fatal("private test directory")
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error("private synthetic remnants require disposal")
		}
	})
	return root
}

func previewFixture(t *testing.T) *syntheticPreview {
	t.Helper()
	p, err := previewSnapshot(previewTestRoot(t))
	if err != nil || p == nil {
		t.Fatal("synthetic native snapshot failed")
	}
	return p
}

func TestSyntheticPreviewSQLiteSnapshot(t *testing.T) {
	p := previewFixture(t)
	for _, path := range []string{p.root, filepath.Join(p.root, "source"), filepath.Join(p.root, "stage")} {
		if err := previewPrivate(path, true); err != nil {
			t.Fatal("nonprivate snapshot directory")
		}
	}
	if err := previewPrivate(p.snapshot, false); err != nil {
		t.Fatal("nonprivate plaintext snapshot")
	}
	data, err := os.ReadFile(p.snapshot)
	if err != nil || len(data) == 0 || !bytes.Equal(data, p.expected) {
		t.Fatal("missing exact snapshot bytes")
	}
	u := url.URL{Scheme: "file", Path: p.snapshot, RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal("open locally generated fixture")
	}
	defer db.Close()
	var state, integrity string
	if err := db.QueryRow("SELECT state FROM household WHERE id='fictional-household'").Scan(&state); err != nil || state != previewFictionalState {
		t.Fatal("snapshot lost committed WAL or included uncommitted state")
	}
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal("locally generated snapshot integrity")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name IN ('parent_access','uid_approvals')").Scan(&count); err != nil || count != 0 {
		t.Fatal("fixture contains authority tables")
	}
	if _, err := os.Stat(filepath.Join(p.root, "hub.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created Hub database")
	}
}

func TestSyntheticPreviewPrivateStorage(t *testing.T) {
	root := previewTestRoot(t)
	for _, kind := range []string{"directory-mode", "file-mode", "symlink", "hardlink", "missing", "directory-as-file"} {
		t.Run(kind, func(t *testing.T) {
			dir, err := os.MkdirTemp(root, "private-")
			if err != nil {
				t.Fatal("mkdir")
			}
			path := filepath.Join(dir, "candidate")
			isDir := false
			switch kind {
			case "directory-mode":
				path = dir
				isDir = true
				err = os.Chmod(dir, 0755)
			case "file-mode":
				err = os.WriteFile(path, nil, 0644)
			case "symlink":
				err = os.Symlink("absent", path)
			case "hardlink":
				err = os.WriteFile(path, nil, 0600)
				if err == nil {
					err = os.Link(path, filepath.Join(dir, "second"))
				}
			case "directory-as-file":
				path = dir
			}
			if err != nil {
				t.Fatal("prepare unsafe fixture")
			}
			if err := previewPrivate(path, isDir); !errors.Is(err, errPreviewRejected) {
				t.Fatal("accepted unsafe storage")
			}
		})
	}
}

func TestSyntheticPreviewStorageOptIn(t *testing.T) {
	root := previewTestRoot(t)
	for _, kind := range []string{"missing-attestation", "missing-tmpdir", "outside-tmpdir"} {
		t.Run(kind, func(t *testing.T) {
			dir, err := os.MkdirTemp(root, "gate-")
			if err != nil {
				t.Fatal("private gate fixture")
			}
			switch kind {
			case "missing-attestation":
				t.Setenv("OMANEST_239_ENCRYPTED_DISPOSABLE", "")
			case "missing-tmpdir":
				t.Setenv("TMPDIR", "")
			case "outside-tmpdir":
				t.Setenv("TMPDIR", filepath.Join(root, "different-volume"))
			}
			if _, err := previewSnapshot(dir); !errors.Is(err, errPreviewRejected) {
				t.Fatal("factory bypassed disposable-storage opt-in")
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatal("opt-in failure created plaintext")
			}
		})
	}
}
