package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// EnsureDatabaseDir creates only the parent of the configured SQLite database.
// PostgreSQL URLs and SQLite temporary/in-memory databases need no directory.
// Plain paths may include modernc SQLite query options; file: URIs are decoded
// as SQLite filenames, including Windows drive paths. In particular,
// file:memory is a disk file; use :memory: or file:...?mode=memory for memory.
// This does not create DataDir unless the database actually resides there.
func EnsureDatabaseDir(dbPath string) error {
	if strings.HasPrefix(dbPath, "postgres://") || strings.HasPrefix(dbPath, "postgresql://") {
		return nil
	}

	path := dbPath
	if strings.HasPrefix(dbPath, "file:") {
		u, err := url.Parse(dbPath)
		if err != nil {
			return fmt.Errorf("parse SQLite file URI: %w", err)
		}
		// SQLite accepts no authority other than localhost in its file URIs.
		if u.Host != "" && u.Host != "localhost" {
			return fmt.Errorf("unsupported SQLite file URI authority %q", u.Host)
		}
		if u.Query().Get("mode") == "memory" {
			return nil
		}
		path = u.Path
		if u.Opaque != "" {
			path, err = url.PathUnescape(u.Opaque)
			if err != nil {
				return fmt.Errorf("decode SQLite file URI: %w", err)
			}
		}
		// file:///C:/... and file://localhost/C:/... name C:\... on Windows.
		if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
			path = path[1:]
		}
		path = filepath.FromSlash(path)
	} else if i := strings.IndexByte(path, '?'); i >= 1 {
		// modernc strips query options only for plain filenames. It does not
		// percent-decode them, or interpret mode=memory without a file: URI.
		path = path[:i]
	}
	if path == "" || path == ":memory:" {
		return nil
	}
	if strings.ContainsRune(path, 0) {
		return fmt.Errorf("SQLite database path contains a NUL character")
	}
	parent := filepath.Dir(path)
	if parent == "." {
		return nil
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		return fmt.Errorf("create SQLite database directory %q: %w", parent, err)
	}
	return nil
}
