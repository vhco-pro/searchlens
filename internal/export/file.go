package export

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// localError marks a failure on this machine, such as a file that cannot be written. It stops the
// command instead of becoming a gap.
type localError struct{ err error }

func (e *localError) Error() string { return e.err.Error() }
func (e *localError) Unwrap() error { return e.err }

// Local marks err as a local failure.
func Local(err error) error { return &localError{err: err} }

// IsLocal reports whether err is a local failure.
func IsLocal(err error) bool {
	var le *localError
	return errors.As(err, &le)
}

// WriteFile writes data to a temporary file in path's directory with mode perm and renames it into
// place, so a reader sees the old file or the new one, never a partial one.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	name := tmp.Name()
	fail := func(err error) error {
		tmp.Close()
		os.Remove(name)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
