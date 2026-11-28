package storetest

import (
	"encoding/json"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
)

// Exercise every SQL read path: losing the override bit on any one of them
// could resurrect shared tools after an explicit clear.
func TestInstallationTools(t *testing.T, s store.Store) {
	u := mustCreateUser(t, s, "tools-author", "Author")
	bot := mustCreateBot(t, s, u.ID, "tools-bot")
	a := mustCreateApp(t, s, u.ID, "Tools", "tools-override")
	shared := json.RawMessage(`[{"name":"shared","command":"shared"}]`)
	if err := s.UpdateAppTools(a.ID, shared); err != nil {
		t.Fatal(err)
	}
	a, err := s.GetApp(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	i, err := s.InstallApp(a.ID, bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateInstallation(i.ID, "tools-handle", i.Config, i.Scopes, true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		tools json.RawMessage
		want  string
	}{
		{"default", nil, "shared"},
		{"override", json.RawMessage(`[{"name":"private","command":"private"}]`), "private"},
		{"clear", json.RawMessage(`[]`), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.tools != nil {
				if err := s.UpdateInstallationTools(i.ID, tc.tools); err != nil {
					t.Fatal(err)
				}
			}
			byID, err := s.GetInstallation(i.ID)
			if err != nil {
				t.Fatal(err)
			}
			byToken, err := s.GetInstallationByToken(i.AppToken)
			if err != nil {
				t.Fatal(err)
			}
			byHandle, err := s.GetInstallationByHandle(bot.ID, "tools-handle")
			if err != nil {
				t.Fatal(err)
			}
			byApp, err := s.ListInstallationsByApp(a.ID)
			if err != nil {
				t.Fatal(err)
			}
			byBot, err := s.ListInstallationsByBot(bot.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(byApp) != 1 || len(byBot) != 1 {
				t.Fatalf("installation lists: app=%d bot=%d", len(byApp), len(byBot))
			}
			for name, inst := range map[string]*store.AppInstallation{"id": byID, "token": byToken, "handle": byHandle, "app": &byApp[0], "bot": &byBot[0]} {
				var tools []store.AppTool
				if err := json.Unmarshal(inst.EffectiveTools(a), &tools); err != nil {
					t.Fatal(err)
				}
				if tc.want == "" {
					if len(tools) != 0 {
						t.Errorf("%s resurrected cleared tools: %+v", name, tools)
					}
				} else if len(tools) != 1 || tools[0].Name != tc.want {
					t.Errorf("%s effective tools = %+v, want %s", name, tools, tc.want)
				}
			}
		})
	}
}
