//go:build ios

package store

import (
	"fmt"
	"os"
	"path/filepath"
)

func defaultDataDirPath() (string, error) {
	// Inside the iOS app sandbox, os.UserConfigDir() points to
	// <Container>/Library/Application Support, which is writable and backed up.
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		home, hErr := os.UserHomeDir()
		if hErr != nil {
			return "", fmt.Errorf("resolve ios data dir: %w", hErr)
		}
		base = filepath.Join(home, "Library", "Application Support")
	}
	return filepath.Join(base, "Mora"), nil
}
