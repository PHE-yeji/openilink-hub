package config

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsDataDir(t *testing.T) {
	for _, tc := range []struct {
		name         string
		legacyDir    bool
		legacyDB     bool
		legacyDBDir  bool
		legacyFile   bool
		nativeExists bool
		noLocal      bool
		noHome       bool
		override     bool
	}{
		{name: "local app data"},
		{name: "profile fallback", noLocal: true},
		{name: "local app data without profile", noHome: true},
		{name: "missing profile variables", noHome: true, noLocal: true},
		{name: "empty legacy directory", legacyDir: true},
		{name: "empty legacy does not mask native", legacyDir: true, nativeExists: true},
		{name: "existing legacy database", legacyDir: true, legacyDB: true},
		{name: "legacy database wins over existing native", legacyDir: true, legacyDB: true, nativeExists: true},
		{name: "legacy database directory is not a database", legacyDir: true, legacyDBDir: true},
		{name: "legacy file is not a data directory", legacyFile: true},
		{name: "override wins over legacy database", legacyDir: true, legacyDB: true, override: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, "用户 资料")
			local := filepath.Join(root, "本地 数据")
			legacy := filepath.Join(home, ".local", "share", "openilink-hub")
			native := filepath.Join(local, "openilink-hub")
			t.Setenv("OIH_DATA_DIR", "")
			t.Setenv("USERPROFILE", home)
			t.Setenv("LOCALAPPDATA", local)
			t.Setenv("XDG_DATA_HOME", filepath.Join(root, "ignored xdg"))
			want := native
			if tc.noLocal {
				t.Setenv("LOCALAPPDATA", "")
				want = filepath.Join(home, "AppData", "Local", "openilink-hub")
			}
			if tc.noHome {
				t.Setenv("USERPROFILE", "")
				if tc.noLocal {
					t.Setenv("TMP", root)
					t.Setenv("TEMP", root)
					want = filepath.Join(root, "openilink-hub")
				}
			}
			if tc.legacyDir {
				if err := os.MkdirAll(legacy, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.legacyDB {
				if err := os.WriteFile(filepath.Join(legacy, "openilink.db"), []byte("existing database"), 0600); err != nil {
					t.Fatal(err)
				}
				want = legacy
			}
			if tc.legacyDBDir {
				if err := os.Mkdir(filepath.Join(legacy, "openilink.db"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.legacyFile {
				if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(legacy, []byte("not a directory"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.nativeExists {
				if err := os.MkdirAll(native, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.override {
				want = filepath.Join(root, "显式 覆盖")
				t.Setenv("OIH_DATA_DIR", want)
			}
			if got := DataDir(); got != want {
				t.Fatalf("DataDir() = %q, want %q", got, want)
			}
			if !tc.legacyDir && !tc.nativeExists {
				if _, err := os.Stat(want); !os.IsNotExist(err) {
					t.Fatalf("DataDir must not create a directory: %v", err)
				}
			}
		})
	}
}

func TestWindowsLegacyDatabaseRetained(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "旧用户 资料")
	local := filepath.Join(root, "新位置 数据")
	legacy := filepath.Join(home, ".local", "share", "openilink-hub")
	native := filepath.Join(local, "openilink-hub")
	t.Setenv("OIH_DATA_DIR", "")
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("XDG_DATA_HOME", "")
	// Both locations already contain different databases. The legacy database
	// must remain selected and neither database may be overwritten or migrated.
	for _, item := range []struct{ dir, value string }{{legacy, "旧数据"}, {native, "新数据"}} {
		if err := os.MkdirAll(item.dir, 0700); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", filepath.Join(item.dir, "openilink.db"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("CREATE TABLE retained (value TEXT); INSERT INTO retained VALUES (?)", item.value); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if got := DefaultDBPath(); got != filepath.Join(legacy, "openilink.db") {
		t.Fatalf("legacy database was bypassed: %q", got)
	}
	if err := EnsureDatabaseDir(DefaultDBPath()); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ dir, value string }{{legacy, "旧数据"}, {native, "新数据"}} {
		db, err := sql.Open("sqlite", filepath.Join(item.dir, "openilink.db"))
		if err != nil {
			t.Fatal(err)
		}
		var got string
		err = db.QueryRow("SELECT value FROM retained").Scan(&got)
		db.Close()
		if err != nil || got != item.value {
			t.Fatalf("database in %s was changed: value=%q err=%v", item.dir, got, err)
		}
	}
}

func TestWindowsLegacyWithoutDatabaseUsesNativeDatabase(t *testing.T) {
	for _, mediaOnly := range []bool{false, true} {
		name := "empty legacy"
		if mediaOnly {
			name = "legacy contains media only"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, "用户 资料")
			local := filepath.Join(root, "本地 数据")
			legacy := filepath.Join(home, ".local", "share", "openilink-hub")
			nativeDB := filepath.Join(local, "openilink-hub", "openilink.db")
			t.Setenv("OIH_DATA_DIR", "")
			t.Setenv("USERPROFILE", home)
			t.Setenv("LOCALAPPDATA", local)
			if err := os.MkdirAll(legacy, 0700); err != nil {
				t.Fatal(err)
			}
			mediaPath := filepath.Join(legacy, "旧媒体.bin")
			if mediaOnly {
				if err := os.WriteFile(mediaPath, []byte("retained media"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Dir(nativeDB), 0700); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", nativeDB)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("CREATE TABLE retained (value TEXT); INSERT INTO retained VALUES ('现有新数据库')"); err != nil {
				db.Close()
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if got := DefaultDBPath(); got != nativeDB {
				t.Fatalf("legacy directory without a database masked populated native database: %q", got)
			}
			if err := EnsureDatabaseDir(DefaultDBPath()); err != nil {
				t.Fatal(err)
			}
			db, err = sql.Open("sqlite", DefaultDBPath())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var got string
			if err := db.QueryRow("SELECT value FROM retained").Scan(&got); err != nil || got != "现有新数据库" {
				t.Fatalf("native database not retained: value=%q err=%v", got, err)
			}
			entries, err := os.ReadDir(legacy)
			if err != nil {
				t.Fatal(err)
			}
			if mediaOnly {
				content, err := os.ReadFile(mediaPath)
				if len(entries) != 1 || err != nil || string(content) != "retained media" {
					t.Fatalf("legacy media was changed: entries=%v content=%q err=%v", entries, content, err)
				}
			} else if len(entries) != 0 {
				t.Fatalf("empty legacy directory was changed: %v", entries)
			}
		})
	}
}
