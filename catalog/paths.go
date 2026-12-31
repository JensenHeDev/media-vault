package catalog

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// A file may already exist via a junction or a second hard link. Reject direct
// aliases of the DB and SQLite sidecars before SQLite can open them for writing.
func localPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("a local -db path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(filepath.VolumeName(abs), `\\`) || strings.Contains(abs[len(filepath.VolumeName(abs)):], ":") ||
		strings.TrimRight(abs, ". ") != abs {
		return "", errors.New("expected a local database filename")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	name := filepath.Join(parent, filepath.Base(abs))
	for _, suffix := range []string{"", "-journal", "-shm", "-wal"} {
		file := name + suffix
		info, err := os.Lstat(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || !singleLink(file) {
			return "", errors.New("database and sidecars must be ordinary, unlinked files")
		}
	}
	return name, nil
}

func outside(name string, source os.FileInfo) error {
	for dir := filepath.Dir(name); ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if os.SameFile(info, source) {
			return errors.New("database and thumbnails must be outside the source")
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	// A preexisting cache must not redirect writes into the media tree or
	// coincide with its root (including differently cased paths).
	info, err := os.Lstat(name + ".thumbs")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || os.SameFile(info, source) {
		return errors.New("invalid thumbnail cache directory")
	}
	return nil
}
