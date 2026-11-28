package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDataDirOverride(t *testing.T) {
	want := filepath.Join(t.TempDir(), "用户 自定义", "数据")
	t.Setenv("OIH_DATA_DIR", want)
	if got := DataDir(); got != want {
		t.Fatalf("DataDir() = %q, want explicit override %q", got, want)
	}
	if got := DefaultDBPath(); got != filepath.Join(want, "openilink.db") {
		t.Fatalf("DefaultDBPath() = %q, want database inside override", got)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatalf("resolving paths must not create data directories: %v", err)
	}
	if err := EnsureDataDir(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("EnsureDataDir did not create override: info=%v err=%v", info, err)
	}
}
