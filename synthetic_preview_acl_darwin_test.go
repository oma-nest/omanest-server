package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSyntheticPreviewACL(t *testing.T) {
	for _, name := range []string{"stage", "quarantine", "candidate"} {
		t.Run(name, func(t *testing.T) {
			root := previewTestRoot(t)
			path := filepath.Join(root, name)
			directory := name != "candidate"
			var err error
			if directory {
				err = os.Mkdir(path, 0700)
			} else {
				err = os.WriteFile(path, nil, 0600)
			}
			if err != nil {
				t.Fatal("create ACL fixture")
			}
			if err := exec.Command("/bin/chmod", "+a", "everyone allow read", path).Run(); err != nil {
				t.Fatal("set ACL")
			}
			t.Cleanup(func() {
				if err := exec.Command("/bin/chmod", "-N", path).Run(); err != nil {
					t.Error("remove test ACL")
				}
			})
			if err := previewPrivate(path, directory); !errors.Is(err, errPreviewRejected) {
				t.Fatal("accepted ACL grant")
			}
		})
	}
}
