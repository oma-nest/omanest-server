//go:build linux || darwin

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupDirectorySync(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			h := start(t, dir)
			if err := h.db.Close(); err != nil {
				t.Fatal(err)
			}
			parent := privateDir(t)
			destination := filepath.Join(parent, "backup.db")
			syncErr := errors.New("injected directory sync failure")
			calls := 0
			var handle *os.File
			err := backupHubWithDirectorySync(dir, destination, func(f *os.File) error {
				calls++
				handle = f
				info, err := f.Stat()
				want, statErr := os.Stat(parent)
				if err != nil || statErr != nil || !info.IsDir() || !os.SameFile(info, want) {
					t.Fatal("sync must target the destination parent directory")
				}
				entries, err := os.ReadDir(parent)
				if err != nil || len(entries) != 1 || entries[0].Name() != "backup.db" {
					t.Fatal("sync must follow publication and temporary name removal")
				}
				if fail {
					return syncErr
				}
				return f.Sync()
			})
			if fail {
				if !errors.Is(err, syncErr) || !strings.Contains(err.Error(), "durability uncertain") {
					t.Errorf("got %v; want wrapped sync error and durability uncertainty", err)
				}
			} else if err != nil {
				t.Errorf("backup failed: %v", err)
			}
			if calls != 1 {
				t.Errorf("directory sync called %d times; want 1", calls)
			}
			if handle != nil {
				if _, err := handle.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Error("directory handle was not closed")
				}
			}
			info, err := os.Stat(destination)
			if err != nil || info.Mode().Perm() != 0600 || info.Size() == 0 {
				t.Fatal("published snapshot must remain intact, including on sync failure")
			}
			entries, err := os.ReadDir(parent)
			if err != nil || len(entries) != 1 || entries[0].Name() != "backup.db" {
				t.Fatal("temporary snapshot leaked")
			}
		})
	}
}
