package sqlite_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
	"github.com/pressly/goose/v3"
)

func TestSQLiteInstallationToolsMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	u, err := db.CreateUser("legacy-tools-author", "Author")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "Legacy", "test", "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.CreateApp(&store.App{OwnerID: u.ID, Name: "Legacy", Slug: "legacy-tools", Tools: json.RawMessage(`[{"name":"shared"}]`)})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for range 3 {
		i, err := db.InstallApp(a.ID, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, i.ID)
	}
	// Model the old schema, whose default [] and explicit [] were identical.
	if err := goose.DownTo(db.DB, "migrations", 9); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE app_installations SET tools=? WHERE id=?", json.RawMessage(`[{"name":"private"}]`), ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE app_installations SET tools=? WHERE id=?", json.RawMessage(`null`), ids[2]); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for index, want := range []string{"shared", "private", "shared"} {
		i, err := db.GetInstallation(ids[index])
		if err != nil {
			t.Fatal(err)
		}
		var tools []store.AppTool
		if err := json.Unmarshal(i.EffectiveTools(a), &tools); err != nil {
			t.Fatal(err)
		}
		if len(tools) != 1 || tools[0].Name != want {
			t.Errorf("legacy row %d effective tools = %+v, want %s", index, tools, want)
		}
	}
}
