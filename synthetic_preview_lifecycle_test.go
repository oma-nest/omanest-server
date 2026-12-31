//go:build linux || darwin

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyntheticPreviewPublicationAndInspection(t *testing.T) {
	p := previewFixture(t)
	id := previewIdentity(t)
	if err := p.publish(id.Recipient(), nil); err != nil {
		t.Fatal("publish failed")
	}
	artifact := filepath.Join(p.root, "preview.age")
	if err := previewPrivate(artifact, false); err != nil {
		t.Fatal("artifact privacy")
	}
	f, err := os.Open(artifact)
	if err != nil {
		t.Fatal("open artifact")
	}
	defer f.Close()
	outcome, err := p.inspect(f, id, nil)
	if err != nil || outcome != previewInspectOnly {
		t.Fatal("missing fixed inspect-only outcome")
	}
	previewNoQuarantine(t, p)
	data, err := os.ReadFile(p.snapshot)
	if err != nil || !bytes.Equal(data, p.expected) {
		t.Fatal("snapshot changed")
	}
}

func TestSyntheticPreviewExistingDestination(t *testing.T) {
	for _, kind := range []string{"file", "empty", "directory", "symlink", "dangling"} {
		t.Run(kind, func(t *testing.T) {
			p := previewFixture(t)
			dest := filepath.Join(p.root, "preview.age")
			var err error
			switch kind {
			case "file":
				err = os.WriteFile(dest, []byte("keep-fictional"), 0600)
			case "empty":
				err = os.WriteFile(dest, nil, 0600)
			case "directory":
				err = os.Mkdir(dest, 0700)
			case "symlink":
				err = os.Symlink(p.snapshot, dest)
			case "dangling":
				err = os.Symlink("missing", dest)
			}
			if err != nil {
				t.Fatal("create existing destination")
			}
			before, err := os.Lstat(dest)
			if err != nil {
				t.Fatal("stat existing")
			}
			old, _ := os.ReadFile(dest)
			if err := p.publish(previewIdentity(t).Recipient(), nil); !errors.Is(err, errPreviewRejected) {
				t.Fatal("accepted existing destination")
			}
			after, err := os.Lstat(dest)
			current, _ := os.ReadFile(dest)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !bytes.Equal(old, current) {
				t.Fatal("changed destination")
			}
		})
	}
}

func TestSyntheticPreviewPublicationFailures(t *testing.T) {
	for _, phase := range []string{"encrypt", "cipher-write", "file-sync", "file-close", "link", "unlink", "directory-sync", "directory-close", "cleanup"} {
		t.Run(phase, func(t *testing.T) {
			p := previewFixture(t)
			id := previewIdentity(t)
			seen := false
			writes := 0
			err := p.publish(id.Recipient(), func(at, path string) error {
				if at == "cipher-write" {
					writes++
					if writes == 1 {
						return nil
					} // Permit the age header, then fail payload/finalization.
				}
				if at == phase {
					seen = true
					return errors.New("fictional-sensitive-error")
				}
				if phase == "cleanup" && at == "encrypt" {
					return errors.New("fictional-sensitive-error")
				}
				return nil
			})
			published := phase == "unlink" || phase == "directory-sync" || phase == "directory-close"
			expected := errPreviewRejected
			if published {
				expected = errPreviewUncertain
			}
			if phase == "cleanup" {
				expected = errPreviewRemnant
			}
			if !seen || !errors.Is(err, expected) || strings.Contains(err.Error(), "fictional-sensitive-error") {
				t.Fatal("missing sanitized failure outcome")
			}
			data, readErr := os.ReadFile(filepath.Join(p.root, "preview.age"))
			if published {
				if readErr != nil {
					t.Fatal("lost published artifact")
				}
				result, err := p.inspect(bytes.NewReader(data), id, nil)
				if err != nil || result != previewInspectOnly {
					t.Fatal("published artifact incomplete")
				}
			} else if !errors.Is(readErr, os.ErrNotExist) {
				t.Fatal("partial final artifact")
			}
			matches, _ := filepath.Glob(filepath.Join(p.root, ".cipher-*"))
			remnant := phase == "unlink" || phase == "cleanup"
			if (len(matches) > 0) != remnant {
				t.Fatal("unexpected temporary remnant outcome")
			}
		})
	}
}

func TestSyntheticPreviewConcurrentPublication(t *testing.T) {
	p := previewFixture(t)
	id := previewIdentity(t)
	results := make(chan error, 4)
	for range 4 {
		go func() { results <- p.publish(id.Recipient(), nil) }()
	}
	count := 0
	for range 4 {
		if <-results == nil {
			count++
		}
	}
	if count != 1 {
		t.Fatal("expected one no-clobber winner")
	}
}

func TestSyntheticPreviewQuarantine(t *testing.T) {
	p := previewFixture(t)
	id := previewIdentity(t)
	valid := previewEncrypted(t, id, previewFrame(p.expected, uint32(len(p.expected))))
	for _, kind := range []string{"wrong-identity", "truncated", "foreign-sqlite", "mode", "cleanup"} {
		t.Run(kind, func(t *testing.T) {
			input := valid
			identity := id
			var hook previewHook
			switch kind {
			case "wrong-identity":
				identity = previewIdentity(t)
			case "truncated":
				input = input[:len(input)-1]
			case "foreign-sqlite":
				input = previewEncrypted(t, id, previewFrame([]byte("fictional foreign database"), 26))
			case "mode":
				hook = func(phase, path string) error {
					if phase == "quarantine-created" {
						return os.Chmod(path, 0755)
					}
					return nil
				}
			case "cleanup":
				hook = func(phase, path string) error {
					if phase == "quarantine-cleanup" {
						return errors.New("fictional-sensitive-error")
					}
					return nil
				}
			}
			result, err := p.inspect(bytes.NewReader(input), identity, hook)
			if err == nil || result != "" || strings.Contains(err.Error(), "fictional-sensitive-error") {
				t.Fatal("accepted invalid or incomplete quarantine")
			}
			if kind != "cleanup" {
				previewNoQuarantine(t, p)
			} else {
				if !errors.Is(err, errPreviewRemnant) {
					t.Fatal("missing remnant outcome")
				}
				matches, _ := filepath.Glob(filepath.Join(p.root, "quarantine-*"))
				if len(matches) != 1 {
					t.Fatal("missing owned remnant")
				}
			}
		})
	}
}

func previewNoQuarantine(t *testing.T, p *syntheticPreview) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(p.root, "quarantine-*"))
	if len(matches) != 0 {
		t.Fatal("unexpected quarantine remnant")
	}
}

// Child exits deliberately without Go defers. Parent inventories only its own
// synthetic disposable directory. This is process death, NOT a power-loss test.
func TestSyntheticPreviewCrashHelper(t *testing.T) {
	root := os.Getenv("OMANEST_239_CRASH_ROOT")
	phase := os.Getenv("OMANEST_239_CRASH_PHASE")
	if root == "" || phase == "" {
		return
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal("exclusive crash root")
	}
	p, err := previewSnapshot(root)
	if err != nil {
		t.Fatal("crash snapshot")
	}
	if phase == "staged" {
		os.Exit(79)
	}
	id := previewIdentity(t)
	var encrypted bytes.Buffer
	if err := previewEncrypt(&encrypted, bytes.NewReader(p.expected), int64(len(p.expected)), id.Recipient()); err != nil {
		t.Fatal("crash encrypt")
	}
	_, _ = p.inspect(&encrypted, id, func(at, path string) error {
		if at == "quarantine-written" {
			os.Exit(79)
		}
		return nil
	})
	t.Fatal("crash point not reached")
}

func TestSyntheticPreviewCrashRemnants(t *testing.T) {
	for _, phase := range []string{"staged", "quarantine-written"} {
		t.Run(phase, func(t *testing.T) {
			root := previewTestRoot(t)
			child := filepath.Join(root, "crash")
			cmd := exec.Command(os.Args[0], "-test.run=^TestSyntheticPreviewCrashHelper$")
			cmd.Env = append(os.Environ(), "OMANEST_239_CRASH_ROOT="+child, "OMANEST_239_CRASH_PHASE="+phase)
			cmd.Stdout = io.Discard
			cmd.Stderr = io.Discard
			var exit *exec.ExitError
			if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 79 {
				t.Fatal("expected abrupt child exit")
			}
			stages, _ := filepath.Glob(filepath.Join(child, "stage", "*.sqlite"))
			if len(stages) != 1 {
				t.Fatal("expected plaintext crash remnant")
			}
			if err := previewPrivate(stages[0], false); err != nil {
				t.Fatal("unsafe stage remnant")
			}
			if phase == "quarantine-written" {
				candidates, _ := filepath.Glob(filepath.Join(child, "quarantine-*", "candidate.sqlite"))
				if len(candidates) != 1 {
					t.Fatal("expected quarantine crash remnant")
				}
				if err := previewPrivate(candidates[0], false); err != nil {
					t.Fatal("unsafe quarantine remnant")
				}
			}
			// A new factory cannot adopt an abandoned operation or reopen its source.
			if _, err := previewSnapshot(child); !errors.Is(err, errPreviewRejected) {
				t.Fatal("adopted crash remnant")
			}
			if _, err := os.Stat(filepath.Join(child, "preview.age")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("crash published an artifact")
			}
		})
	}
}
