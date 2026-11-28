package app

import (
	"encoding/json"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
)

// Replacing an installation's tools must remove shared commands from that
// installation, without removing them from another installation of the same app.
func TestMatchCommand_InstallationToolsReplaceShared(t *testing.T) {
	d := newMatchDispatcher(&mockAppStore{
		apps: map[string]*store.App{"shared": {ID: "shared", Tools: json.RawMessage(`[{"name":"default","command":"default"}]`)}},
		installations: []store.AppInstallation{
			{ID: "custom", AppID: "shared", Handle: "custom", Enabled: true, ToolsOverride: true, Tools: json.RawMessage(`[{"name":"private","command":"private"}]`)},
			{ID: "legacy", AppID: "shared", Handle: "legacy", Enabled: true, Tools: json.RawMessage(`[]`)},
			{ID: "disabled", AppID: "shared", Handle: "disabled", Enabled: false, Tools: json.RawMessage(`[{"name":"private","command":"private"}]`)},
		},
	})
	for _, tc := range []struct{ content, id string }{
		{"/default args", "legacy"},
		{"/private args", "custom"},
		{"@custom /private args", "custom"},
		{"@legacy /default args", "legacy"},
		{"@custom /default args", ""},
		{"@disabled /private args", ""},
		{"@missing /default args", ""},
	} {
		t.Run(tc.content, func(t *testing.T) {
			got, _, args, err := d.MatchCommand("bot", tc.content)
			if err != nil {
				t.Fatal(err)
			}
			if args != "args" {
				t.Errorf("args = %q", args)
			}
			if tc.id == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected command recipients: %+v", got)
				}
			} else if len(got) != 1 || got[0].ID != tc.id {
				t.Fatalf("command recipients = %+v, want only %s", got, tc.id)
			}
		})
	}
}
