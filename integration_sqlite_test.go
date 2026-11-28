package main

import (
	"testing"

	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func TestIntegrationFixtureDefaultsToSQLite(t *testing.T) {
	t.Setenv("TEST_DATABASE_URL", "")
	opened := false
	t.Run("open", func(t *testing.T) {
		db := testDB(t)
		defer db.Close()
		opened = true
		if _, ok := any(db).(*sqlite.DB); !ok {
			t.Fatalf("default fixture type = %T; want SQLite without external services", db)
		}
	})
	if !opened {
		t.Fatal("default integration fixture skipped instead of opening SQLite")
	}
}
