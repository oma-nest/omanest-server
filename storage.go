//go:build linux || darwin

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
)

// prepareHubStorage secures storage before SQLite can read credentials or create
// a database. Only the current user (and root) may control the directory tree.
func prepareHubStorage(dir string) (string, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	absolute, err = canonicalStorageAlias(absolute)
	if err != nil {
		return "", err
	}
	path := string(filepath.Separator)
	parts := strings.Split(strings.TrimPrefix(absolute, path), path)
	for i, part := range parts {
		path = filepath.Join(path, part)
		leaf := i == len(parts)-1
		if err := secureStorageDirectory(path, leaf); err != nil {
			return "", err
		}
	}
	database := filepath.Join(absolute, "hub.db")
	if err := secureStorageFile(database, true); err != nil {
		return "", err
	}
	// SQLite may open existing recovery files during initialization as well.
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if err := secureStorageFile(database+suffix, false); err != nil {
			return "", err
		}
	}
	if _, err := privateBackupDestination(filepath.Join(absolute, "backup.db")); err != nil {
		return "", err
	}
	return database, nil
}

// macOS exposes its system temporary directories through /var -> private/var.
// Only this system alias is permitted: resolving the entire supplied path would
// also hide user-controlled symlinks from the no-follow checks below.
func canonicalStorageAlias(absolute string) (string, error) {
	if runtime.GOOS != "darwin" || (absolute != "/var" && !strings.HasPrefix(absolute, "/var/")) {
		return absolute, nil
	}
	info, err := os.Lstat("/var")
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return absolute, nil
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return "", errors.New("untrusted storage alias")
	}
	// Root ownership of the link alone is insufficient if its parent permits
	// replacement. Require a root-owned, non-writable parent without ACL grants.
	root, err := os.Lstat("/")
	if err != nil {
		return "", err
	}
	rootStat, ok := root.Sys().(*syscall.Stat_t)
	if !ok || !root.IsDir() || rootStat.Uid != 0 || root.Mode().Perm()&0022 != 0 {
		return "", errors.New("untrusted storage alias parent")
	}
	if err := storageACL("/"); err != nil {
		return "", err
	}
	target, err := os.Readlink("/var")
	if err != nil {
		return "", err
	}
	if target != "private/var" && target != "/private/var" {
		return "", errors.New("unsupported storage alias target")
	}
	// The caller checks every canonical ancestor, including /private and
	// /private/var, before creating storage. No target symlinks are followed.
	return "/private/var" + strings.TrimPrefix(absolute, "/var"), nil
}

func secureStorageDirectory(path string, leaf bool) error {
	// Each parent has already been checked before creating or opening its child.
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return errors.New("unsupported storage directory")
	}
	owned := stat.Uid == uint32(os.Geteuid())
	if leaf {
		if !owned {
			return errors.New("storage directory must be owned by this user")
		}
	} else if (!owned && stat.Uid != 0) || (info.Mode().Perm()&0022 != 0 && info.Mode()&os.ModeSticky == 0) {
		return errors.New("untrusted storage ancestor")
	}
	if err := storageACL(path); err != nil {
		return err
	}
	if leaf {
		return f.Chmod(0700)
	}
	return nil
}

// Open without following links and validate the descriptor before chmod. O_EXCL
// and mode 0600 make initial creation private regardless of the process umask.
func secureStorageFile(path string, create bool) error {
	flags := syscall.O_RDWR | syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_CLOEXEC
	fd, err := syscall.Open(path, flags, 0)
	if errors.Is(err, syscall.ENOENT) {
		if !create {
			return nil
		}
		fd, err = syscall.Open(path, flags|syscall.O_CREAT|syscall.O_EXCL, 0600)
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return errors.New("database must be an owned regular file with one link")
	}
	if err := storageACL(path); err != nil {
		return err
	}
	return f.Chmod(0600)
}

func storageACL(path string) error {
	// macOS ACL grants are independent of mode bits. Denials grant no access.
	// Linux POSIX ACL grants are bounded by the group permission mask.
	if runtime.GOOS == "darwin" {
		output, err := exec.Command("/bin/ls", "-lde", path).Output()
		if err != nil {
			return errors.New("cannot assure storage ACL privacy")
		}
		return parseStorageACL(output)
	}
	return nil
}

// parseStorageACL accepts only deny entries, including unresolved macOS UUIDs.
func parseStorageACL(output []byte) error {
	if len(output) == 0 || output[len(output)-1] != '\n' {
		return errors.New("cannot assure storage ACL privacy")
	}
	deny := regexp.MustCompile(`^[ \t]+[0-9]+: ((user|group):[^ \t]+|[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}) deny [a-z_]+(,[a-z_]+)*$`)
	for _, line := range strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")[1:] {
		if !deny.MatchString(line) {
			return errors.New("cannot assure storage ACL privacy")
		}
	}
	return nil
}
