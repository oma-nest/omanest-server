package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBackupRejectsACLDirectory(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	h.db.Close()
	parent := privateDir(t)
	if err := exec.Command("/bin/chmod", "+a", "everyone allow read,search", parent).Run(); err != nil {
		t.Fatal("could not set test ACL")
	}
	t.Cleanup(func() { exec.Command("/bin/chmod", "-N", parent).Run() })
	if _, err := runHub(t, dir, "backup", filepath.Join(parent, "backup.db")); err == nil {
		t.Fatal("accepted directory with ACL access")
	}
}

func TestBackupAllowsDenyOnlyACLDirectory(t *testing.T) {
	parent := privateDir(t)
	if err := exec.Command("/bin/chmod", "+a", "everyone deny delete", parent).Run(); err != nil {
		t.Fatal("could not set test ACL")
	}
	t.Cleanup(func() { exec.Command("/bin/chmod", "-N", parent).Run() })
	if _, err := privateBackupDestination(filepath.Join(parent, "backup.db")); err != nil {
		t.Fatal("deny-only ACL should not grant access")
	}
}
