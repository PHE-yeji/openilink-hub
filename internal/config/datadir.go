package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// DataDir returns the platform-standard data directory for openilink-hub.
//
// OIH_DATA_DIR overrides every platform default, including root/service users.
// On Windows, ~/.local/share/openilink-hub is reused in place only when its
// openilink.db is a regular file, even if the new default also has a database.
// An empty legacy directory, or other files without that database, does not
// select it. Legacy files are never moved, deleted or merged. Otherwise
// LOCALAPPDATA/openilink-hub is used, falling back to
// USERPROFILE/AppData/Local/openilink-hub. XDG_DATA_HOME does not affect Windows.
//
//	Linux:       ~/.local/share/openilink-hub/
//	macOS:       ~/Library/Application Support/openilink-hub/
//	root/service: /var/lib/openilink-hub/
func DataDir() string {
	if dir := os.Getenv("OIH_DATA_DIR"); dir != "" {
		return dir
	}
	if runtime.GOOS == "windows" {
		home, _ := os.UserHomeDir()
		if home != "" {
			legacy := filepath.Join(home, ".local", "share", "openilink-hub")
			if info, err := os.Stat(filepath.Join(legacy, "openilink.db")); err == nil && info.Mode().IsRegular() {
				return legacy
			}
		}
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "openilink-hub")
		}
		if home != "" {
			return filepath.Join(home, "AppData", "Local", "openilink-hub")
		}
		// A Windows process with neither profile variable has no persistent
		// per-user default. Report the temporary fallback rather than choosing
		// an unrelated drive-root Unix path.
		fallback := filepath.Join(os.TempDir(), "openilink-hub")
		fmt.Fprintf(os.Stderr, "warning: LOCALAPPDATA and USERPROFILE are not defined, falling back to %s; set OIH_DATA_DIR for persistent data\n", fallback)
		return fallback
	}
	if os.Getuid() == 0 {
		return "/var/lib/openilink-hub"
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		fmt.Fprintf(os.Stderr, "warning: cannot determine home directory: %v, falling back to /var/lib/openilink-hub\n", err)
		return "/var/lib/openilink-hub"
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "openilink-hub")
	default:
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			return filepath.Join(xdg, "openilink-hub")
		}
		return filepath.Join(home, ".local", "share", "openilink-hub")
	}
}

// DefaultDBPath returns the default SQLite database path.
func DefaultDBPath() string {
	return filepath.Join(DataDir(), "openilink.db")
}

// EnsureDataDir creates the data directory if it doesn't exist.
func EnsureDataDir() error {
	return os.MkdirAll(DataDir(), 0700)
}
