package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	appdelivery "github.com/openilink/openilink-hub/internal/app"
	"github.com/openilink/openilink-hub/internal/store"
)

func TestDashboardInstallationExposesToolOverride(t *testing.T) {
	env := setupTestEnv(t)
	app := createTestApp(t, env.store, env.user.ID, "Tools", "dashboard-tools", nil)
	bot := createTestBot(t, env.store, env.user.ID, "Bot")
	inst := installTestApp(t, env.store, app.ID, bot.ID)
	for _, tc := range []struct {
		name     string
		tools    json.RawMessage
		override bool
	}{
		{"inherited", nil, false},
		{"replacement", json.RawMessage(`[{"name":"private"}]`), true},
		{"explicit empty", json.RawMessage(`[]`), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.tools != nil {
				if err := env.store.UpdateInstallationTools(inst.ID, tc.tools); err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range []string{fmt.Sprintf("/api/apps/%s/installations/%s", app.ID, inst.ID), fmt.Sprintf("/api/bots/%s/apps", bot.ID)} {
				resp := doJSON(t, env.ts, "GET", path, nil, withCookie(env.cookie))
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("%s status %d", path, resp.StatusCode)
				}
				var raw json.RawMessage
				if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
					t.Fatal(err)
				}
				var item map[string]any
				if raw[0] == '[' {
					var list []map[string]any
					if err := json.Unmarshal(raw, &list); err != nil {
						t.Fatal(err)
					}
					if len(list) != 1 {
						t.Fatalf("list = %+v", list)
					}
					item = list[0]
				} else if err := json.Unmarshal(raw, &item); err != nil {
					t.Fatal(err)
				}
				if item["tools_override"] != tc.override {
					t.Errorf("%s override = %v, want %v", path, item["tools_override"], tc.override)
				}
			}
		})
	}
}

// Both owner and member tokens are installation credentials, never shared
// definition credentials. Test separate author A and installers B/C on real SQL.
func TestBotAPI_ToolsAreInstallationScoped(t *testing.T) {
	for _, registry := range []string{"", "builtin", "https://registry.example"} {
		for _, installerIsAuthor := range []bool{false, true} {
			t.Run(registry+map[bool]string{false: "/member", true: "/author"}[installerIsAuthor], func(t *testing.T) {
				env := setupTestEnv(t)
				b, err := env.store.CreateUser("installer-b", "B")
				if err != nil {
					t.Fatal(err)
				}
				c, err := env.store.CreateUser("installer-c", "C")
				if err != nil {
					t.Fatal(err)
				}
				owner := b.ID
				if installerIsAuthor {
					owner = env.user.ID
				}
				app, err := env.store.CreateApp(&store.App{OwnerID: env.user.ID, Name: "Shared", Slug: "shared-tools", Registry: registry,
					Tools: json.RawMessage(`[{"name":"original","command":"original"}]`), Scopes: json.RawMessage(`["tools:write"]`)})
				if err != nil {
					t.Fatal(err)
				}
				botB := createTestBot(t, env.store, owner, "B bot")
				botC := createTestBot(t, env.store, c.ID, "C bot")
				instB := installTestApp(t, env.store, app.ID, botB.ID)
				instC := installTestApp(t, env.store, app.ID, botC.ID)
				resp := doJSON(t, env.ts, "PUT", "/bot/v1/app/tools", map[string]any{"tools": json.RawMessage(`[{"name":"private","command":"private"}]`)}, withBearer(instB.AppToken))
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("update status = %d", resp.StatusCode)
				}
				body := decodeJSON(t, resp)
				if body["scope"] != "installation" {
					t.Errorf("update scope = %v", body["scope"])
				}
				shared, err := env.store.GetApp(app.ID)
				if err != nil {
					t.Fatal(err)
				}
				var sharedTools []store.AppTool
				if err := json.Unmarshal(shared.Tools, &sharedTools); err != nil {
					t.Fatal(err)
				}
				if len(sharedTools) != 1 || sharedTools[0].Name != "original" {
					t.Errorf("installer changed shared definition: %s", shared.Tools)
				}
				updated, err := env.store.GetInstallation(instB.ID)
				if err != nil {
					t.Fatal(err)
				}
				var ownTools []store.AppTool
				if err := json.Unmarshal(updated.Tools, &ownTools); err != nil {
					t.Fatal(err)
				}
				if len(ownTools) != 1 || ownTools[0].Name != "private" {
					t.Errorf("own installation tools = %s", updated.Tools)
				}
				d := appdelivery.NewDispatcher(env.store)
				for _, tc := range []struct{ bot, command, id string }{
					{botB.ID, "/private", instB.ID}, {botB.ID, "/original", ""},
					{botC.ID, "/original", instC.ID}, {botC.ID, "/private", ""},
				} {
					got, _, _, err := d.MatchCommand(tc.bot, tc.command)
					if err != nil {
						t.Fatal(err)
					}
					if tc.id == "" {
						if len(got) != 0 {
							t.Errorf("%s on %s leaked recipients: %+v", tc.command, tc.bot, got)
						}
					} else if len(got) != 1 || got[0].ID != tc.id {
						t.Errorf("%s on %s recipients = %+v, want %s", tc.command, tc.bot, got, tc.id)
					}
				}
				for _, endpoint := range []string{"/bot/v1/app/tools", "/bot/v1/installation/tools"} {
					for _, state := range []string{"no-scope", "disabled"} {
						scopes := json.RawMessage(`[]`)
						if state == "disabled" {
							scopes = json.RawMessage(`["tools:write"]`)
						}
						if err := env.store.UpdateInstallation(instB.ID, "", instB.Config, scopes, state != "disabled"); err != nil {
							t.Fatal(err)
						}
						resp := doJSON(t, env.ts, "PUT", endpoint, map[string]any{"tools": []any{}}, withBearer(instB.AppToken))
						resp.Body.Close()
						if resp.StatusCode != http.StatusForbidden {
							t.Errorf("%s %s status = %d", endpoint, state, resp.StatusCode)
						}
					}
				}
			})
		}
	}
}

func TestBotAPI_ToolsRejectNull(t *testing.T) {
	env := setupTestEnv(t)
	app := createTestApp(t, env.store, env.user.ID, "Tools", "null-tools", []string{"tools:write"})
	bot := createTestBot(t, env.store, env.user.ID, "Bot")
	inst := installTestApp(t, env.store, app.ID, bot.ID)
	for _, endpoint := range []string{"/bot/v1/app/tools", "/bot/v1/installation/tools"} {
		resp := doJSON(t, env.ts, "PUT", endpoint, map[string]any{"tools": nil}, withBearer(inst.AppToken))
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s accepted null: status %d", endpoint, resp.StatusCode)
		}
	}
}

func TestBotAPI_EmptyToolsDisableOnlyOwnInstallation(t *testing.T) {
	for _, endpoint := range []string{"/bot/v1/app/tools", "/bot/v1/installation/tools"} {
		t.Run(endpoint, func(t *testing.T) {
			env := setupTestEnv(t)
			app := createTestApp(t, env.store, env.user.ID, "Shared", "clear-tools", []string{"tools:write"})
			if err := env.store.UpdateAppTools(app.ID, json.RawMessage(`[{"name":"run","command":"run"}]`)); err != nil {
				t.Fatal(err)
			}
			bot := createTestBot(t, env.store, env.user.ID, "Bot")
			cleared := installTestApp(t, env.store, app.ID, bot.ID)
			inherited := installTestApp(t, env.store, app.ID, bot.ID)
			resp := doJSON(t, env.ts, "PUT", endpoint, map[string]any{"tools": []any{}}, withBearer(cleared.AppToken))
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("clear status = %d", resp.StatusCode)
			}
			got, _, _, err := appdelivery.NewDispatcher(env.store).MatchCommand(bot.ID, "/run")
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].ID != inherited.ID {
				t.Errorf("command recipients after clear = %+v, want only %s", got, inherited.ID)
			}
		})
	}
}
