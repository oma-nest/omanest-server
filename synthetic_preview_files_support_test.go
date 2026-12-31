//go:build linux || darwin

package main

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"filippo.io/age"
)

// Fixed fictional IDs follow the shared two-profile fixture. This deliberately
// is NOT a Hub schema: no credentials, sessions, invitations, or UID approvals.
const previewFictionalState = `{"deviceId":"test-desktop","profiles":[{"id":"child-a","dailyMinutes":60},{"id":"child-b","dailyMinutes":90}]}`

type syntheticPreview struct {
	root, snapshot string
	expected       []byte
}

// The only source creator is this fixed synthetic factory. No existing database
// is accepted. All operation paths are fresh children of a private test root.
func previewSnapshot(root string) (*syntheticPreview, error) {
	if err := previewStorageRoot(root); err != nil {
		return nil, errPreviewRejected
	}
	for _, name := range []string{"source", "stage"} {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			return nil, errPreviewRejected
		}
		if err := previewPrivate(path, true); err != nil {
			return nil, errPreviewRejected
		}
	}
	source := filepath.Join(root, "source", "fictional.sqlite")
	f, err := os.OpenFile(source, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, errPreviewRejected
	}
	if err := f.Close(); err != nil {
		return nil, errPreviewRejected
	}
	if err := previewPrivate(source, false); err != nil {
		return nil, errPreviewRejected
	}
	uri := url.URL{Scheme: "file", Path: source, RawQuery: "mode=rw"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, errPreviewRejected
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA temp_store=MEMORY; PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; CREATE TABLE household(id TEXT PRIMARY KEY, state TEXT NOT NULL)"); err != nil {
		return nil, errPreviewRejected
	}
	if _, err := db.Exec("INSERT INTO household VALUES('fictional-household',?)", previewFictionalState); err != nil {
		return nil, errPreviewRejected
	}
	// Keep a writer transaction open to prove the independent native snapshot sees
	// committed WAL state and excludes this uncommitted mutation.
	tx, err := db.Begin()
	if err != nil {
		return nil, errPreviewRejected
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE household SET state='uncommitted-fictional'"); err != nil {
		return nil, errPreviewRejected
	}
	uri.RawQuery = "mode=ro"
	reader, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, errPreviewRejected
	}
	defer reader.Close()
	reader.SetMaxOpenConns(1)
	if _, err := reader.Exec("PRAGMA temp_store=MEMORY"); err != nil {
		return nil, errPreviewRejected
	}
	stage, err := os.CreateTemp(filepath.Join(root, "stage"), "snapshot-*.sqlite")
	if err != nil {
		return nil, errPreviewRejected
	}
	path := stage.Name()
	if err := stage.Close(); err != nil {
		return nil, errPreviewRejected
	}
	if err := previewPrivate(path, false); err != nil {
		return nil, errPreviewRejected
	}
	if _, err := reader.Exec("VACUUM INTO ?", path); err != nil {
		return nil, errPreviewRejected
	}
	if err := previewPrivate(path, false); err != nil {
		return nil, errPreviewRejected
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() < 1 || info.Size() > previewMaxPlain {
		return nil, errPreviewRejected
	}
	expected, err := os.ReadFile(path)
	if err != nil {
		return nil, errPreviewRejected
	}
	return &syntheticPreview{root: root, snapshot: path, expected: expected}, nil
}

// Fail closed; never repair supplied permissions. Existing production helpers
// check ancestors/ACLs, then this stricter leaf check forbids links and modes.
// Root and same-UID replacement attacks remain outside the trusted-host model.
func previewPrivate(path string, directory bool) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return errPreviewRejected
	}
	path, err = canonicalStorageAlias(path)
	if err != nil {
		return errPreviewRejected
	}
	for ancestor := path; ; ancestor = filepath.Dir(ancestor) {
		info, err := os.Lstat(ancestor)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return errPreviewRejected
		}
		if filepath.Dir(ancestor) == ancestor {
			break
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return errPreviewRejected
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return errPreviewRejected
	}
	if directory {
		if !info.IsDir() || info.Mode().Perm() != 0700 {
			return errPreviewRejected
		}
		if _, err := privateBackupDestination(filepath.Join(path, "unused")); err != nil {
			return errPreviewRejected
		}
	} else {
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || stat.Nlink != 1 {
			return errPreviewRejected
		}
		if _, err := privateBackupDestination(path); err != nil {
			return errPreviewRejected
		}
	}
	if err := storageACL(path); err != nil {
		return errPreviewRejected
	}
	return nil
}

type previewHook func(phase, path string) error

var errPreviewUncertain = errors.New("synthetic artifact published; durability uncertain")
var errPreviewRemnant = errors.New("synthetic preview private remnants require disposal")

const previewInspectOnly = "synthetic fixture bytes matched; freshness unverified; not authorized for activation"

func previewCheckpoint(hook previewHook, phase, path string) error {
	if hook != nil {
		return hook(phase, path)
	}
	return nil
}

// Publication is confined to this fixture's root. Hooks inject operation
// failures, not real ENOSPC or power loss. Never wrap underlying error strings.
func (p *syntheticPreview) publish(recipient *age.X25519Recipient, hook previewHook) (result error) {
	if err := previewPrivate(p.root, true); err != nil {
		return errPreviewRejected
	}
	if err := previewPrivate(p.snapshot, false); err != nil {
		return errPreviewRejected
	}
	source, err := os.Open(p.snapshot)
	if err != nil {
		return errPreviewRejected
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return errPreviewRejected
	}
	f, err := os.CreateTemp(p.root, ".cipher-*")
	if err != nil {
		return errPreviewRejected
	}
	temp := f.Name()
	published := false
	defer func() {
		_ = f.Close()
		if !published {
			if previewCheckpoint(hook, "cleanup", temp) != nil || os.Remove(temp) != nil {
				result = errPreviewRemnant
			}
		}
	}()
	if err := previewPrivate(temp, false); err != nil {
		return errPreviewRejected
	}
	if previewCheckpoint(hook, "encrypt", temp) != nil {
		return errPreviewRejected
	}
	if err := previewEncrypt(previewCipherWriter{f, hook}, source, info.Size(), recipient); err != nil {
		return errPreviewRejected
	}
	if previewCheckpoint(hook, "file-sync", temp) != nil || f.Sync() != nil {
		return errPreviewRejected
	}
	if previewCheckpoint(hook, "file-close", temp) != nil || f.Close() != nil {
		return errPreviewRejected
	}
	destination := filepath.Join(p.root, "preview.age")
	if previewCheckpoint(hook, "link", destination) != nil || os.Link(temp, destination) != nil {
		return errPreviewRejected
	}
	published = true
	// After link, never remove the final name, even if later operations fail.
	if previewCheckpoint(hook, "unlink", temp) != nil || os.Remove(temp) != nil {
		return errPreviewUncertain
	}
	parent, err := os.Open(p.root)
	if err != nil {
		return errPreviewUncertain
	}
	defer parent.Close()
	if previewCheckpoint(hook, "directory-sync", p.root) != nil || parent.Sync() != nil {
		return errPreviewUncertain
	}
	if previewCheckpoint(hook, "directory-close", p.root) != nil || parent.Close() != nil {
		return errPreviewUncertain
	}
	return nil
}

// This is byte validation against a known, locally generated fixture ONLY.
// Imported SQLite is never opened: a general hostile-SQLite inspector, schema
// migration, data import and credential recovery are explicitly absent.
func (p *syntheticPreview) inspect(src io.Reader, id *age.X25519Identity, hook previewHook) (outcome string, result error) {
	if err := previewPrivate(p.root, true); err != nil {
		return "", errPreviewRejected
	}
	dir, err := os.MkdirTemp(p.root, "quarantine-*")
	if err != nil {
		return "", errPreviewRejected
	}
	defer func() {
		if previewCheckpoint(hook, "quarantine-cleanup", dir) != nil || os.RemoveAll(dir) != nil {
			outcome = ""
			result = errPreviewRemnant
		}
	}()
	if previewCheckpoint(hook, "quarantine-created", dir) != nil || previewPrivate(dir, true) != nil {
		return "", errPreviewRejected
	}
	path := filepath.Join(dir, "candidate.sqlite")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", errPreviewRejected
	}
	defer f.Close()
	if previewPrivate(path, false) != nil {
		return "", errPreviewRejected
	}
	if err := previewDecrypt(f, src, id); err != nil {
		return "", errPreviewRejected
	}
	if f.Sync() != nil || f.Close() != nil {
		return "", errPreviewRejected
	}
	if previewCheckpoint(hook, "quarantine-written", path) != nil || previewPrivate(path, false) != nil {
		return "", errPreviewRejected
	}
	// Only at complete age authentication and EOF may exact fixture validation run.
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, p.expected) {
		return "", errPreviewRejected
	}
	return previewInspectOnly, nil
}

// Inject write/finalization failures after the real age header has been written.
type previewCipherWriter struct {
	file *os.File
	hook previewHook
}

func (w previewCipherWriter) Write(data []byte) (int, error) {
	if previewCheckpoint(w.hook, "cipher-write", w.file.Name()) != nil {
		return 0, errPreviewRejected
	}
	return w.file.Write(data)
}

// Enforce the opt-in at the factory itself, including the crash-test child.
// This remains an operator attestation, not filesystem encryption detection.
func previewStorageRoot(root string) error {
	base := os.Getenv("TMPDIR")
	if os.Getenv("OMANEST_239_ENCRYPTED_DISPOSABLE") != "1" || base == "" {
		return errPreviewRejected
	}
	base, err := filepath.Abs(base)
	if err != nil {
		return errPreviewRejected
	}
	base, err = canonicalStorageAlias(base)
	if err != nil {
		return errPreviewRejected
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return errPreviewRejected
	}
	absolute, err = canonicalStorageAlias(absolute)
	if err != nil {
		return errPreviewRejected
	}
	relative, err := filepath.Rel(base, absolute)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return errPreviewRejected
	}
	return previewPrivate(root, true)
}
