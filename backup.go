//go:build linux || darwin

package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
)

// backupHub uses SQLite's consistent snapshot, including committed WAL pages.
// Link publishes without replacing any existing directory entry, even a symlink.
func backupHub(dir, destination string) error {
	return backupHubWithDirectorySync(dir, destination, (*os.File).Sync)
}

func backupHubWithDirectorySync(dir, destination string, syncDirectory func(*os.File) error) error {
	destination, err := privateBackupDestination(destination)
	if err != nil {
		return err
	}
	source, err := filepath.Abs(filepath.Join(dir, "hub.db"))
	if err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: source, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	f, err := os.CreateTemp(filepath.Dir(destination), ".hub-backup-*")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	info, err := f.Stat()
	if err != nil || info.Mode().Perm() != 0600 {
		f.Close()
		return errors.New("cannot assure snapshot permissions")
	}
	if err := f.Close(); err != nil {
		return err
	}
	if _, err := db.Exec("VACUUM INTO ?", temp); err != nil {
		return err
	}
	snapshotURI := url.URL{Scheme: "file", Path: temp, RawQuery: "mode=ro"}
	snapshot, err := sql.Open("sqlite", snapshotURI.String())
	if err != nil {
		return err
	}
	var households int
	err = snapshot.QueryRow("SELECT count(*) FROM household WHERE id=1 AND length(parent)=43 AND length(state)>0").Scan(&households)
	closeErr := snapshot.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if households != 1 {
		return errors.New("not an initialized Hub database")
	}
	f, err = os.OpenFile(temp, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = f.Sync()
	closeErr = f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Link(temp, destination); err != nil {
		return err
	}
	// Keep the published destination on any subsequent failure: its durability
	// is uncertain, and removing it could destroy the only usable backup.
	if err := os.Remove(temp); err != nil {
		return fmt.Errorf("backup published; durability uncertain: remove temporary name: %w", err)
	}
	parent, err := os.Open(filepath.Dir(destination))
	if err != nil {
		return fmt.Errorf("backup published; durability uncertain: open parent directory: %w", err)
	}
	err = syncDirectory(parent)
	closeErr = parent.Close()
	if err != nil || closeErr != nil {
		return fmt.Errorf("backup published; durability uncertain: finalize parent directory: %w", errors.Join(err, closeErr))
	}
	return nil
}

// Only trusted Unix directory trees are supported. Other users must not be
// able to replace ancestors while SQLite opens its snapshot by pathname.
func privateBackupDestination(destination string) (string, error) {
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(absolute))
	if err != nil {
		return "", err
	}
	for path := parent; ; path = filepath.Dir(path) {
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.IsDir() {
			return "", errors.New("unsupported backup directory")
		}
		if err := storageACL(path); err != nil {
			return "", err
		}
		owned := stat.Uid == uint32(os.Geteuid())
		if path == parent {
			if !owned || info.Mode().Perm() != 0700 {
				return "", errors.New("backup parent must be owned by this user and mode 0700")
			}
		} else if (!owned && stat.Uid != 0) || (info.Mode().Perm()&0022 != 0 && info.Mode()&os.ModeSticky == 0) {
			return "", errors.New("untrusted backup ancestor")
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	return filepath.Join(parent, filepath.Base(absolute)), nil
}
