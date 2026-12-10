package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// TakeLegacyFile reads a file the core used before the database held its
// contents (the M1 automations.json, decision 0011) and renames it to
// path+".imported", so it is taken once. A missing file returns nil.
func TakeLegacyFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the path is the core's own data directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := os.Rename(path, path+".imported"); err != nil {
		return nil, fmt.Errorf("renaming %s: %w", path, err)
	}
	return data, nil
}
