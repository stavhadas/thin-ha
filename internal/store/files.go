package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Files keeps small secret files in one directory of the data directory,
// such as the HTTPS keys in tls/. Names are constants of the caller.
type Files struct{ dir string }

// NewFiles returns the files of dir, which is created on the first write.
func NewFiles(dir string) Files { return Files{dir: dir} }

// Read returns a file's contents, nil if there is no such file.
func (f Files) Read(name string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(f.dir, name)) //nolint:gosec // the path is the core's own data directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	return data, nil
}

// Write replaces a file in one step, readable only by the hub's user. After
// a power cut the file has either the old or the new contents.
func (f Files) Write(name string, data []byte) (err error) {
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return fmt.Errorf("writing %s: %w", name, err)
	}
	tmp, err := os.CreateTemp(f.dir, name+".*.tmp") // mode 0600
	if err != nil {
		return fmt.Errorf("writing %s: %w", name, err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			err = fmt.Errorf("writing %s: %w", name, err)
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(f.dir, name))
}

// Remove deletes a file; a missing one is fine.
func (f Files) Remove(name string) error {
	if err := os.Remove(filepath.Join(f.dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", name, err)
	}
	return nil
}
