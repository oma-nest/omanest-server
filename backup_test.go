package main

import (
	"bytes"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHubCLI(t *testing.T) {
	if os.Getenv("OMANEST_CLI_TEST") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Args = append([]string{"hub"}, os.Args[i+1:]...)
			break
		}
	}
	main()
	os.Exit(0)
}

func runHub(t *testing.T, dir string, args ...string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestHubCLI$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), "OMANEST_CLI_TEST=1", "OMANEST_DATA="+dir)
	return cmd.CombinedOutput()
}

func TestBackupRestoresPopulatedDatabase(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	a := addChild(t, h, "Synthetic A")
	b := addChild(t, h, "Synthetic B")
	d := addDevice(t, h, a["id"].(string))
	addDevice(t, h, b["id"].(string))
	var invite, auth obj
	call(t, h, h.key, "/api/invite", obj{"id": d["id"]}, 200, &invite)
	call(t, h, "", "/api/enroll", obj{"invite": invite["invite"]}, 200, &auth)
	a["paused"] = true
	call(t, h, h.key, "/api/profiles", a, 200, &a)
	var want []byte
	if err := h.db.QueryRow("SELECT state FROM household").Scan(&want); err != nil {
		t.Fatal(err)
	}
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(privateDir(t), "backup.db")
	output, err := runHub(t, dir, "backup", dest)
	if err != nil {
		t.Fatalf("backup command failed: %v", err)
	}
	if len(output) != 0 {
		t.Fatal("backup should produce no output")
	}
	info, err := os.Stat(dest)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("backup must exist with mode 0600")
	}
	// Restoration is test-only, into a separate directory; never reopen the original.
	restoredDir := t.TempDir()
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoredDir, "hub.db"), data, 0600); err != nil {
		t.Fatal(err)
	}
	restored := start(t, restoredDir)
	var got []byte
	if err := restored.db.QueryRow("SELECT state FROM household").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if restored.key != h.key || !bytes.Equal(want, got) {
		t.Fatal("restored household differs")
	}
	var integrity string
	if err := restored.db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal("invalid restored database")
	}
	token := auth["token"].(string)
	var policy obj
	call(t, restored, token, "/api/policy", nil, 200, &policy)
	if len(policy["profiles"].([]any)) != 1 || policy["profiles"].([]any)[0].(obj)["id"] != a["id"] {
		t.Fatal("restored sibling isolation failed")
	}
	call(t, restored, token, "/api/ack", obj{"revision": 1}, 409, nil)
	call(t, restored, token, "/api/ack", obj{"revision": 2}, 200, nil)
}

func TestBackupRejectsUnsafeParents(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	h.db.Close()
	for _, mode := range []os.FileMode{0755, 0770, 0710} {
		t.Run(mode.String(), func(t *testing.T) {
			parent := t.TempDir()
			if err := os.Chmod(parent, mode); err != nil {
				t.Fatal(err)
			}
			if _, err := runHub(t, dir, "backup", filepath.Join(parent, "backup.db")); err == nil {
				t.Fatal("accepted nonprivate parent")
			}
			entries, _ := os.ReadDir(parent)
			if len(entries) != 0 {
				t.Fatal("left backup artifacts")
			}
			info, _ := os.Stat(parent)
			if info.Mode().Perm() != mode {
				t.Fatal("changed existing parent permissions")
			}
		})
	}
}

func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBackupRejectsInvalidSources(t *testing.T) {
	for _, kind := range []string{"missing-directory", "missing-database", "empty", "corrupt", "foreign"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			switch kind {
			case "missing-directory":
				dir = filepath.Join(dir, "absent")
			case "empty":
				if err := os.WriteFile(filepath.Join(dir, "hub.db"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				if err := os.WriteFile(filepath.Join(dir, "hub.db"), []byte("synthetic-secret-invalid-sqlite"), 0600); err != nil {
					t.Fatal(err)
				}
			case "foreign":
				db, err := sql.Open("sqlite", filepath.Join(dir, "hub.db"))
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec("CREATE TABLE unrelated (id INTEGER)")
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			parent := privateDir(t)
			output, err := runHub(t, dir, "backup", filepath.Join(parent, "backup.db"))
			if err == nil {
				t.Fatal("accepted invalid source")
			}
			if bytes.Contains(output, []byte("synthetic-secret")) {
				t.Fatal("leaked database contents")
			}
			entries, _ := os.ReadDir(parent)
			if len(entries) != 0 {
				t.Fatal("left backup artifacts on failure")
			}
			if kind == "missing-directory" {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("created source directory")
				}
			}
			if kind == "missing-database" {
				entries, _ := os.ReadDir(dir)
				if len(entries) != 0 {
					t.Fatal("created source database")
				}
			}
		})
	}
}

func TestBackupRefusesExistingDestinations(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	h.db.Close()
	for _, kind := range []string{"file", "empty-file", "symlink", "dangling-symlink", "directory", "source"} {
		t.Run(kind, func(t *testing.T) {
			parent := privateDir(t)
			dest := filepath.Join(parent, "backup.db")
			target := filepath.Join(parent, "target")
			switch kind {
			case "file":
				os.WriteFile(dest, []byte("keep"), 0644)
			case "empty-file":
				os.WriteFile(dest, nil, 0644)
			case "symlink":
				os.WriteFile(target, []byte("keep"), 0600)
				if err := os.Symlink(target, dest); err != nil {
					t.Fatal(err)
				}
			case "dangling-symlink":
				if err := os.Symlink(target, dest); err != nil {
					t.Fatal(err)
				}
			case "directory":
				os.Mkdir(dest, 0700)
			case "source":
				dest = filepath.Join(dir, "hub.db")
				os.Chmod(dir, 0700)
			}
			before, err := os.Lstat(dest)
			if err != nil {
				t.Fatal(err)
			}
			original, _ := os.ReadFile(dest)
			if _, err := runHub(t, dir, "backup", dest); err == nil {
				t.Fatal("overwrote existing destination")
			}
			after, err := os.Lstat(dest)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Fatal("changed destination")
			}
			current, _ := os.ReadFile(dest)
			if !bytes.Equal(original, current) {
				t.Fatal("changed destination contents")
			}
			entries, _ := os.ReadDir(parent)
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".hub-backup-") {
					t.Fatal("temporary file leaked")
				}
			}
		})
	}
}

func TestBackupConcurrentNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	h.db.Close()
	dest := filepath.Join(privateDir(t), "backup.db")
	results := make(chan error, 8)
	for range 8 {
		go func() { _, err := runHub(t, dir, "backup", dest); results <- err }()
	}
	successes := 0
	for range 8 {
		if <-results == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("got %d successful publishers; want one", successes)
	}
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil || len(entries) != 1 {
		t.Fatal("temporary files remain")
	}
}

func TestBackupSnapshotIncludesCommittedWAL(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	if _, err := h.db.Exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	addChild(t, h, "Synthetic committed")
	var want []byte
	if err := h.db.QueryRow("SELECT state FROM household").Scan(&want); err != nil {
		t.Fatal(err)
	}
	tx, err := h.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE household SET state=?", []byte("uncommitted")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(privateDir(t), "snapshot.db")
	if _, err := runHub(t, dir, "backup", dest); err != nil {
		t.Fatal("WAL snapshot failed")
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	restoredDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(restoredDir, "hub.db"), data, 0600); err != nil {
		t.Fatal(err)
	}
	restored := start(t, restoredDir)
	var got []byte
	if err := restored.db.QueryRow("SELECT state FROM household").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, got) {
		t.Fatal("snapshot lost committed WAL state or included uncommitted state")
	}
}

func TestBackupMissingParentAndUsage(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	h.db.Close()
	parent := filepath.Join(privateDir(t), "absent")
	if _, err := runHub(t, dir, "backup", filepath.Join(parent, "backup.db")); err == nil {
		t.Fatal("created missing parent")
	}
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Fatal("created parent")
	}
	for _, args := range [][]string{{"backup"}, {"backup", "a", "b"}} {
		missing := filepath.Join(t.TempDir(), "absent")
		if _, err := runHub(t, missing, args...); err == nil {
			t.Fatal("accepted invalid arguments")
		}
		if _, err := os.Stat(missing); !os.IsNotExist(err) {
			t.Fatal("usage initialized database")
		}
	}
	output, err := runHub(t, dir, "key")
	if err != nil || string(output) != h.key+"\n" {
		t.Fatal("key command changed")
	}
}
