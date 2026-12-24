//go:build linux || darwin

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestPrepareHubStorageTrustedSystemAlias(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS system alias")
	}
	info, err := os.Lstat("/var")
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Skip("/var system alias unavailable")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		t.Skip("/var is not root-owned")
	}
	target, err := filepath.EvalSymlinks("/var")
	if err != nil || target != "/private/var" {
		t.Skip("standard /var alias unavailable")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(base, target+"/") {
		t.Skip("system temporary directory is not under /private/var")
	}
	dir := filepath.Join("/var", strings.TrimPrefix(base, target+"/"), "data")
	got, err := prepareHubStorage(dir)
	if err != nil {
		t.Fatalf("trusted root-owned /var alias rejected: %v", err)
	}
	want := filepath.Join(base, "data", "hub.db")
	if got != want {
		t.Fatalf("storage path not canonical: got %q, want %q", got, want)
	}
	requireMode(t, filepath.Dir(want), 0700)
	requireMode(t, want, 0600)
}

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != want {
		t.Fatalf("expected mode %04o", want)
	}
}

func TestOpenHubPrivateStorage(t *testing.T) {
	for _, kind := range []string{"new-directory", "owned-0755", "existing-0644", "invalid-database"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			path := filepath.Join(dir, "hub.db")
			var key string
			var state []byte
			if kind != "new-directory" {
				if err := os.Mkdir(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "existing-0644" {
				h := start(t, dir)
				addChild(t, h, "Synthetic migration")
				key = h.key
				if err := h.db.QueryRow("SELECT state FROM household").Scan(&state); err != nil {
					t.Fatal(err)
				}
				h.db.Close()
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "invalid-database" {
				if err := os.WriteFile(path, []byte("not SQLite"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if kind != "new-directory" {
				if err := os.Chmod(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			h, err := openHub(dir)
			if h != nil {
				defer h.db.Close()
			}
			// Even a failed SQLite initialization must have secured storage first.
			requireMode(t, dir, 0700)
			requireMode(t, path, 0600)
			if kind == "invalid-database" {
				if err == nil {
					t.Fatal("accepted invalid database")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if key != "" {
				var got []byte
				if err := h.db.QueryRow("SELECT state FROM household").Scan(&got); err != nil {
					t.Fatal(err)
				}
				if h.key != key || !bytes.Equal(got, state) {
					t.Fatal("migration changed household")
				}
			}
			h.db.Close()
			if err := backupHub(dir, filepath.Join(dir, "backup.db")); err != nil {
				t.Fatal("backup in initialized data directory failed")
			}
		})
	}
}

func TestOpenHubRejectsUnsafeStorage(t *testing.T) {
	for _, kind := range []string{"directory-symlink", "ancestor-symlink", "database-symlink", "database-hardlink", "database-directory", "writable-ancestor", "journal-symlink", "wal-hardlink", "shm-symlink", "unowned-directory", "unowned-database"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, "data")
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "hub.db")
			target := filepath.Join(base, "target")
			if err := os.WriteFile(target, nil, 0644); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "directory-symlink":
				dir = filepath.Join(base, "link")
				if err := os.Symlink(filepath.Join(base, "data"), dir); err != nil {
					t.Fatal(err)
				}
			case "ancestor-symlink":
				link := filepath.Join(base, "link")
				if err := os.Symlink(dir, link); err != nil {
					t.Fatal(err)
				}
				dir = filepath.Join(link, "nested")
			case "journal-symlink", "shm-symlink":
				suffix := "-journal"
				if kind == "shm-symlink" {
					suffix = "-shm"
				}
				if err := os.Symlink(target, path+suffix); err != nil {
					t.Fatal(err)
				}
			case "wal-hardlink":
				if err := os.Link(target, path+"-wal"); err != nil {
					t.Fatal(err)
				}
			case "database-symlink":
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "database-hardlink":
				if err := os.Link(target, path); err != nil {
					t.Fatal(err)
				}
			case "database-directory":
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			case "writable-ancestor":
				if err := os.Chmod(base, 0777); err != nil {
					t.Fatal(err)
				}
			case "unowned-directory", "unowned-database":
				// Docker's build-stage tests run as root and exercise real ownership.
				if os.Geteuid() != 0 {
					t.Skip("requires chown privilege; exercised in Docker build")
				}
				unowned := dir
				if kind == "unowned-database" {
					if err := os.WriteFile(path, nil, 0644); err != nil {
						t.Fatal(err)
					}
					unowned = path
				}
				if err := os.Chown(unowned, 10001, 10001); err != nil {
					t.Fatal(err)
				}
			}
			h, err := openHub(dir)
			if h != nil {
				h.db.Close()
			}
			if err == nil {
				t.Fatal("accepted unsafe storage")
			}
			info, statErr := os.Stat(target)
			if statErr != nil || info.Size() != 0 || info.Mode().Perm() != 0644 {
				t.Fatal("modified external target")
			}
		})
	}
}

func TestParseStorageACL(t *testing.T) {
	const header = "drwx------  2 owner staff 64 Jan 1 00:00 /synthetic\n"
	const uuid = "ABCDEFAB-CDEF-ABCD-EFAB-CDEF0000000C"
	for _, tc := range []struct {
		name    string
		output  string
		wantErr bool
	}{
		{"no-acl", header, false},
		{"named-group-deny", header + " 0: group:everyone deny delete\n", false},
		{"named-user-deny", header + " 0: user:synthetic deny read,write\n", false},
		{"uuid-deny", header + " 0: " + uuid + " deny delete\n", false},
		{"lowercase-uuid-deny", header + " 0: " + strings.ToLower(uuid) + " deny delete\n", false},
		{"multiple-denials", header + " 0: group:everyone deny delete\n 1: " + uuid + " deny read,write\n", false},
		{"uuid-allow", header + " 0: " + uuid + " allow read\n", true},
		{"uuid-grant", header + " 0: " + uuid + " grant read\n", true},
		{"mixed-deny-allow", header + " 0: " + uuid + " deny delete\n 1: " + uuid + " allow read\n", true},
		{"named-group-allow", header + " 0: group:everyone allow read\n", true},
		{"named-user-allow", header + " 0: user:synthetic allow read\n", true},
		{"short-uuid", header + " 0: ABCDEFAB-CDEF-ABCD-EFAB-CDEF0000000 deny delete\n", true},
		{"long-uuid", header + " 0: " + uuid + "0 deny delete\n", true},
		{"nonhex-uuid", header + " 0: ZBCDEFAB-CDEF-ABCD-EFAB-CDEF0000000C deny delete\n", true},
		{"uuid-without-hyphens", header + " 0: " + strings.ReplaceAll(uuid, "-", "") + " deny delete\n", true},
		{"bare-name", header + " 0: everyone deny delete\n", true},
		{"missing-index", header + " " + uuid + " deny delete\n", true},
		{"missing-permissions", header + " 0: " + uuid + " deny \n", true},
		{"empty-permission", header + " 0: " + uuid + " deny read,,write\n", true},
		{"trailing-permission-comma", header + " 0: " + uuid + " deny delete,\n", true},
		{"trailing-grant", header + " 0: " + uuid + " deny delete allow read\n", true},
		{"extra-line", header + " 0: " + uuid + " deny delete\nunrecognized\n", true},
		{"blank-entry", header + "\n", true},
		{"truncated-output", header + " 0: " + uuid + " deny delete", true},
		{"empty-output", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := parseStorageACL([]byte(tc.output)); (err != nil) != tc.wantErr {
				t.Fatalf("parseStorageACL error = %v; want error: %v", err, tc.wantErr)
			}
		})
	}
}
