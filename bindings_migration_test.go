//go:build linux || darwin

package main

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Generate a real offline database with the actual merged #236 implementation,
// not today's schema minus a table. No database or credentials are checked in.
// Source-only exports (including the Docker build context) lack Git history and
// explicitly skip this test; run it from a checkout to verify migration.
func TestBindingsMigrationFromPrevious236Copy(t *testing.T) {
	const previous = "bd5b06e7944572d9e1b501bfbecf6083b5dc4f0a"
	if _, err := os.Stat(".git"); os.IsNotExist(err) {
		t.Skip("requires checkout with #236 Git history; source-only Docker build cannot generate historical database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "git", "cat-file", "-e", previous+"^{commit}").Run(); err != nil {
		t.Skip("requires pinned #236 Git history; unavailable in shallow checkouts (no automatic fetch)")
	}
	archive, err := exec.CommandContext(ctx, "git", "archive", "--format=tar", previous).Output()
	if err != nil {
		t.Fatal("cannot archive pinned #236 source")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	account, err := user.LookupId(strconv.Itoa(os.Geteuid()))
	if err != nil {
		t.Fatal(err)
	}
	scratch, err := bindingsMigrationScratch(home, account.HomeDir)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(scratch, "omanest-240-migration-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error("could not remove owned migration scratch directory")
		}
	})
	source := filepath.Join(root, "previous")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(archive))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !filepath.IsLocal(h.Name) {
			t.Fatal("nonlocal archive path")
		}
		path := filepath.Join(source, h.Name)
		switch h.Typeflag {
		case tar.TypeXGlobalHeader:
			// git archive records the source commit in a global PAX header.
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0700); err != nil {
				t.Fatal(err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("unexpected archive entry")
		}
	}
	if err := os.WriteFile(filepath.Join(source, "generate236_test.go"), []byte(generate236Test), 0600); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "previous.db")
	cmd := exec.CommandContext(ctx, "go", "test", "-count=1", "-run", "^TestGenerate236Database$", ".")
	cmd.Dir = source
	cmd.Env = append(os.Environ(), "OMANEST_236_TEST_BACKUP="+backup, "TMPDIR="+root)
	if err := cmd.Run(); err != nil {
		t.Fatal("previous #236 database generation failed (output suppressed to protect fixture)")
	}
	old, err := sql.Open("sqlite", "file:"+backup+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	var count int
	if err := old.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='uid_approvals'").Scan(&count); err != nil || count != 0 {
		t.Fatal("historical database already has approvals table")
	}
	var key, parentBefore string
	var raw []byte
	if err := old.QueryRow("SELECT parent,state FROM household WHERE id=1").Scan(&key, &raw); err != nil {
		t.Fatal(err)
	}
	if err := old.QueryRow("SELECT json_array(time_zone,setup_digest,setup_expires,session_digest,session_expires) FROM parent_access WHERE id=1").Scan(&parentBefore); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hub.db"), data, 0600); err != nil {
		t.Fatal(err)
	}
	h := start(t, dir)
	var parentAfter string
	if err := h.db.QueryRow("SELECT json_array(time_zone,setup_digest,setup_expires,session_digest,session_expires) FROM parent_access WHERE id=1").Scan(&parentAfter); err != nil {
		t.Fatal(err)
	}
	if h.key != key || !bytes.Equal(raw, householdBytes(t, h)) || parentBefore != parentAfter {
		t.Fatal("migration rewrote exact parent key, household bytes or parent access")
	}
	if err := h.db.QueryRow("SELECT count(*) FROM uid_approvals").Scan(&count); err != nil || count != 0 {
		t.Fatal("migration failed to create empty approvals table")
	}
	// Verify existing enrolled devices fail closed before any parent edit.
	session := localParent(t, dir, key, "login")
	var state obj
	call(t, h, session, "/api/state", nil, 200, &state)
	devices := state["devices"].([]any)
	if len(devices) != 2 || len(state["profiles"].([]any)) != 2 {
		t.Fatal("historical synthetic fixture incomplete")
	}
	for _, entry := range devices {
		d := entry.(obj)
		if d["paired"] != true {
			t.Fatal("historical device was not enrolled")
		}
		f := bindingFixture{dir: dir, h: h}
		got := inspectBindings(t, f, d["id"].(string))
		if got["approved"] != false || got["approvalRevision"] != float64(0) || len(got["assignments"].([]any)) != 0 {
			t.Fatal("migration fabricated approvals")
		}
		// Re-enrollment gives the test a fresh token without persisting or
		// exporting the previous process's bearer secrets. It grants no mapping.
		call(t, h, session, "/api/revoke", obj{"id": d["id"]}, 200, nil)
		var invite, auth obj
		call(t, h, session, "/api/invite", obj{"id": d["id"]}, 200, &invite)
		call(t, h, "", "/api/enroll", obj{"invite": invite["invite"]}, 200, &auth)
		call(t, h, auth["token"].(string), approvalsPath, nil, 200, &got)
		if got["deviceId"] != d["id"] || got["approved"] != false || got["approvalRevision"] != float64(0) || len(got["assignments"].([]any)) != 0 {
			t.Fatal("migrated device gained approvals through enrollment")
		}
	}
	// Opening the copy must not mutate the actual historical backup.
	after, err := os.ReadFile(backup)
	if err != nil || !bytes.Equal(data, after) {
		t.Fatal("migration modified source backup")
	}
	t.Log("actual #236 offline copy migrated; exact parent key, household bytes and parent access preserved; no approvals granted")
}

// The environment must name the effective user's registered HOME exactly.
// Do not resolve aliases: that would hide symlinks from the component checks.
func bindingsMigrationScratch(home, registeredHome string) (string, error) {
	if !filepath.IsAbs(home) || home != registeredHome || filepath.Clean(home) != home {
		return "", errors.New("migration scratch requires registered HOME")
	}
	scratch := filepath.Join(home, ".hermes", "cache", "scratch")
	path := string(filepath.Separator)
	parts := append([]string{""}, strings.Split(strings.TrimPrefix(scratch, path), path)...)
	for _, part := range parts {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		// Create only descendants of the verified HOME, one component at a time.
		// Existing unsafe directories are rejected, never chmodded into acceptance.
		if errors.Is(err, os.ErrNotExist) && strings.HasPrefix(path, home+string(filepath.Separator)) {
			if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return "", err
			}
			info, err = os.Lstat(path)
		}
		if err != nil {
			return "", err
		}
		if err := bindingsMigrationDirectory(info, path == scratch); err != nil {
			return "", err
		}
		// Reuse the storage utility's macOS ACL checks as well as Unix mode checks.
		if err := storageACL(path); err != nil {
			return "", err
		}
	}
	return scratch, nil
}

func bindingsMigrationDirectory(info os.FileInfo, private bool) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("migration scratch requires directories without symlinks")
	}
	owned := stat.Uid == uint32(os.Geteuid())
	if private {
		if !owned || info.Mode()&(os.ModePerm|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0700 {
			return errors.New("migration scratch must be owned and mode 0700")
		}
	} else if (!owned && stat.Uid != 0) || info.Mode().Perm()&0022 != 0 {
		return errors.New("untrusted migration scratch ancestor")
	}
	return nil
}

type bindingsMigrationOwnerInfo struct {
	os.FileInfo
	stat syscall.Stat_t
}

func (info bindingsMigrationOwnerInfo) Sys() any { return &info.stat }

func TestBindingsMigrationScratchOwnership(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		uid     uint32
		private bool
		wantErr bool
	}{
		{"owned-scratch", uint32(os.Geteuid()), true, false},
		{"unowned-scratch", uint32(os.Geteuid()) + 1, true, true},
		{"unowned-ancestor", uint32(os.Geteuid()) + 1, false, true},
		{"root-ancestor", 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Synthetic stat metadata exercises foreign ownership without chown or root.
			info := bindingsMigrationOwnerInfo{FileInfo: info, stat: syscall.Stat_t{Uid: tc.uid}}
			if err := bindingsMigrationDirectory(info, tc.private); (err != nil) != tc.wantErr {
				t.Fatalf("directory ownership error = %v; want error: %v", err, tc.wantErr)
			}
		})
	}
}

func TestBindingsMigrationScratch(t *testing.T) {
	account, err := user.LookupId(strconv.Itoa(os.Geteuid()))
	if err != nil {
		t.Fatal(err)
	}
	// Keep fixtures out of shared temporary ancestors; never change the real
	// HOME or its existing .hermes tree. Each synthetic HOME is removed below.
	base, err := os.MkdirTemp(account.HomeDir, ".omanest-240-scratch-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(base); err != nil {
			t.Error(err)
		}
	})
	for _, kind := range []string{
		"new", "existing", "unregistered-home", "empty-home", "relative-home",
		"scratch-readable", "scratch-group-writable", "scratch-world-writable",
		"home-writable", "hermes-writable", "cache-writable", "cache-sticky-writable",
		"home-symlink", "hermes-symlink", "cache-symlink", "scratch-symlink",
		"scratch-file",
	} {
		t.Run(kind, func(t *testing.T) {
			home := filepath.Join(base, kind)
			scratch := filepath.Join(home, ".hermes", "cache", "scratch")
			if err := os.MkdirAll(scratch, 0700); err != nil {
				t.Fatal(err)
			}
			registered := home
			changed := ""
			var mode os.FileMode
			switch kind {
			case "new":
				if err := os.RemoveAll(filepath.Join(home, ".hermes")); err != nil {
					t.Fatal(err)
				}
			case "unregistered-home":
				registered = account.HomeDir
			case "empty-home":
				home = ""
				t.Chdir(filepath.Join(base, kind))
			case "relative-home":
				home = "."
				t.Chdir(filepath.Join(base, kind))
			case "scratch-readable":
				changed, mode = scratch, 0755
			case "scratch-group-writable":
				changed, mode = scratch, 0720
			case "scratch-world-writable":
				changed, mode = scratch, 0702
			case "home-writable":
				changed, mode = home, 0777
			case "hermes-writable":
				changed, mode = filepath.Join(home, ".hermes"), 0770
			case "cache-writable":
				changed, mode = filepath.Dir(scratch), 0777
			case "cache-sticky-writable":
				changed, mode = filepath.Dir(scratch), 0777|os.ModeSticky
			case "home-symlink", "hermes-symlink", "cache-symlink", "scratch-symlink":
				link := scratch
				switch kind {
				case "home-symlink":
					link = home
				case "hermes-symlink":
					link = filepath.Join(home, ".hermes")
				case "cache-symlink":
					link = filepath.Dir(scratch)
				}
				target := link + "-target"
				if err := os.Rename(link, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
			case "scratch-file":
				if err := os.Remove(scratch); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(scratch, []byte("synthetic sentinel"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if changed != "" {
				if err := os.Chmod(changed, mode); err != nil {
					t.Fatal(err)
				}
			}
			got, err := bindingsMigrationScratch(home, registered)
			if kind == "new" || kind == "existing" {
				if err != nil || got != scratch {
					t.Fatalf("safe scratch: got %q, error %v", got, err)
				}
				requireMode(t, scratch, 0700)
			} else if err == nil || got != "" {
				t.Errorf("accepted unsafe scratch (%s)", kind)
			}
			if changed != "" {
				info, err := os.Lstat(changed)
				if err != nil || info.Mode().Perm() != mode.Perm() || info.Mode()&os.ModeSticky != mode&os.ModeSticky {
					t.Error("changed unsafe directory permissions")
				}
			}
		})
	}
}

const generate236Test = `package main
import (
 "os"
 "testing"
)
func TestGenerate236Database(t *testing.T) {
 dir := t.TempDir()
 h := start(t, dir)
 for _, name := range []string{"Synthetic migration A", "Synthetic migration B"} {
  p := addChild(t, h, name)
  d := addDevice(t, h, p["id"].(string))
  var invite, auth obj
  call(t, h, h.key, "/api/invite", obj{"id": d["id"]}, 200, &invite)
  call(t, h, "", "/api/enroll", obj{"invite": invite["invite"]}, 200, &auth)
 }
 code := localParent(t, dir, "", "setup-code")
 localParent(t, dir, code, "claim", "UTC")
 localParent(t, dir, h.key, "login")
 if err := h.db.Close(); err != nil { t.Fatal(err) }
 if err := backupHub(dir, os.Getenv("OMANEST_236_TEST_BACKUP")); err != nil { t.Fatal(err) }
}
`
