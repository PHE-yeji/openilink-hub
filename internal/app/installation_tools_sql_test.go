package app

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func TestMatchCommand_ExplicitEmptyToolsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tools.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	u, err := db.CreateUser("author", "Author")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := db.CreateBot(u.ID, "Bot", "test", "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.CreateApp(&store.App{OwnerID: u.ID, Name: "Shared", Slug: "shared", Tools: json.RawMessage(`[{"name":"run","command":"run"}]`)})
	if err != nil {
		t.Fatal(err)
	}
	cleared, err := db.InstallApp(a.ID, bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := db.InstallApp(a.ID, bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateInstallationTools(cleared.ID, json.RawMessage(`[]`)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d := NewDispatcher(db)
	got, _, _, err := d.MatchCommand(bot.ID, "/run")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != legacy.ID {
		t.Fatalf("/run recipients after reopen = %+v, want only inherited installation %s", got, legacy.ID)
	}
}
