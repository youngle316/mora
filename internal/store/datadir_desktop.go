//go:build !ios

package store

import (
	"fmt"
	"os"
	"path/filepath"
)

func defaultDataDirPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".mora"), nil
}
