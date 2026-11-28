package postgres_test

import (
	"encoding/json"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/pressly/goose/v3"
)

func TestPostgresInstallationToolsMigration(t *testing.T) {
	db := testPGStore(t)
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
	if err := goose.DownTo(db.DB, "migrations", 38); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE app_installations SET tools=$1 WHERE id=$2", json.RawMessage(`[{"name":"private"}]`), ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE app_installations SET tools=$1 WHERE id=$2", json.RawMessage(`null`), ids[2]); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db.DB, "migrations"); err != nil {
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
