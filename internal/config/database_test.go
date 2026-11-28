package config

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestExplicitDatabaseParent(t *testing.T) {
	root := t.TempDir()
	unrelated := filepath.Join(root, "unrelated default")
	t.Setenv("OIH_DATA_DIR", unrelated)
	dbPath := filepath.Join(root, "数据库 路径", "嵌套 目录", "hub.db")
	if err := EnsureDatabaseDir(dbPath); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE retained (value TEXT)"); err != nil {
		t.Fatalf("explicit database parent was not prepared: %v", err)
	}
	if _, err := os.Stat(unrelated); !os.IsNotExist(err) {
		t.Fatalf("explicit database must not create unrelated default directory: %v", err)
	}
}

func TestDatabaseDSNRetainsDataAtActualPath(t *testing.T) {
	for _, kind := range []string{"plain", "plain relative", "plain query", "plain percent hash plus", "plain mode memory", "file URI", "file fragment", "file opaque", "file relative", "file memory is a disk file", "localhost URI"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("OIH_DATA_DIR", filepath.Join(root, "unrelated default"))
			path := filepath.Join(root, "数据库 路径", "二级", "hub.db")
			dsn := path
			switch kind {
			case "plain relative":
				dsn = filepath.Join("relative 中文", "nested", "hub.db")
				path = filepath.Join(root, dsn)
			case "plain query":
				dsn += "?_pragma=busy_timeout(5000)&ignored=must/not/create"
			case "plain percent hash plus":
				path = filepath.Join(root, "数据库 %20 # +", "hub.db")
				dsn = path
			case "plain mode memory":
				dsn += "?mode=memory"
			case "file URI", "file fragment", "localhost URI":
				path = filepath.Join(root, "数据库 空格 # % +", "二级", "hub.db")
				uriPath := filepath.ToSlash(path)
				if runtime.GOOS == "windows" {
					uriPath = "/" + uriPath
				}
				u := url.URL{Scheme: "file", Path: uriPath, RawQuery: "_pragma=busy_timeout(5000)"}
				if kind == "localhost URI" {
					u.Host = "localhost"
				}
				if kind == "file fragment" {
					u.RawQuery = ""
					u.Fragment = "ignored/fragment"
				}
				dsn = u.String()
			case "file opaque":
				dsn = "file:" + filepath.ToSlash(path) + "?cache=shared"
			case "file relative":
				dsn = "file:relative%20中文/nested/hub.db?cache=shared"
				path = filepath.Join(root, "relative 中文", "nested", "hub.db")
			case "file memory is a disk file":
				dsn = "file:memory"
				path = filepath.Join(root, "memory")
			}
			if err := EnsureDatabaseDir(dsn); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", dsn)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("CREATE TABLE retained (value TEXT); INSERT INTO retained VALUES ('中文 retained')"); err != nil {
				db.Close()
				t.Fatalf("open prepared database: %v", err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("SQLite database was not written to actual path %q: %v", path, err)
			}
			// Preparing an existing database must never replace or truncate it.
			if err := EnsureDatabaseDir(dsn); err != nil {
				t.Fatal(err)
			}
			db, err = sql.Open("sqlite", dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var got string
			if err := db.QueryRow("SELECT value FROM retained").Scan(&got); err != nil || got != "中文 retained" {
				t.Fatalf("existing database was not retained: value=%q err=%v", got, err)
			}
			if _, err := os.Stat(filepath.Join(root, "unrelated default")); !os.IsNotExist(err) {
				t.Fatalf("unrelated default directory created: %v", err)
			}
			// The only directories should be ancestors of the actual database.
			if err := filepath.WalkDir(root, func(p string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() && p != root && !strings.HasPrefix(filepath.Dir(path)+string(os.PathSeparator), p+string(os.PathSeparator)) {
					t.Errorf("unwanted directory created: %s", p)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDatabaseWithoutDiskCreatesNoDirectories(t *testing.T) {
	for _, dsn := range []string{
		"", ":memory:", ":memory:?cache=shared", "file:", "file::memory:?cache=shared",
		"file:memory?mode=memory&cache=shared", "file:absent/nested/memory?mode=memory",
		"postgres://user:secret@localhost/db", "postgresql://localhost/db?sslmode=disable",
	} {
		t.Run(dsn, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("OIH_DATA_DIR", filepath.Join(root, "unrelated default"))
			if err := EnsureDatabaseDir(dsn); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(dsn, "postgres") {
				db, err := sql.Open("sqlite", dsn)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec("CREATE TABLE memory_check (value TEXT)"); err != nil {
					db.Close()
					t.Fatalf("memory/temp DSN: %v", err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("memory/temp/PostgreSQL DSN changed filesystem: entries=%v err=%v", entries, err)
			}
		})
	}
}

func TestDatabaseParentErrors(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.WriteFile("blocked", []byte("retain me"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dsn := range []string{"blocked/nested/hub.db", "file:bad%ZZ/path/hub.db", "file://remote/absent/hub.db", "file:bad%00/path/hub.db"} {
		if err := EnsureDatabaseDir(dsn); err == nil {
			t.Errorf("EnsureDatabaseDir(%q) should fail", dsn)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "blocked" {
		t.Fatalf("bad DSNs created unwanted paths: entries=%v err=%v", entries, err)
	}
}
