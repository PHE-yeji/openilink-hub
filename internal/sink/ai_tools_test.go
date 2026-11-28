package sink

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openilink/openilink-hub/internal/ai"
	appdelivery "github.com/openilink/openilink-hub/internal/app"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/memstore"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type toolsReplyProvider struct {
	provider.Provider
	sent []provider.OutboundMessage
}

func (p *toolsReplyProvider) Send(_ context.Context, msg provider.OutboundMessage) (string, error) {
	p.sent = append(p.sent, msg)
	return "sent", nil
}

func TestAIReplyRejectsToolsChangedDuringCompletion(t *testing.T) {
	for _, tc := range []struct{ name, replacement, responseTool string }{
		{"cleared advertised tool", `[]`, "removed"},
		{"new tool was not advertised", `[{"name":"private"}]`, "private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := sqlite.Open(filepath.Join(t.TempDir(), "tools.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			u, err := db.CreateUser("tools-author", "Author")
			if err != nil {
				t.Fatal(err)
			}
			bot, err := db.CreateBot(u.ID, "Bot", "test", "", json.RawMessage(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			var appCalls atomic.Int32
			webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				appCalls.Add(1)
				w.Write([]byte(`{"reply":"executed"}`))
			}))
			defer webhook.Close()
			t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", strings.TrimPrefix(webhook.URL, "http://"))
			app, err := db.CreateApp(&store.App{OwnerID: u.ID, Name: "Tools", Slug: "delayed-tools", WebhookURL: webhook.URL, Tools: json.RawMessage(`[{"name":"removed"}]`)})
			if err != nil {
				t.Fatal(err)
			}
			inst, err := db.InstallApp(app.ID, bot.ID)
			if err != nil {
				t.Fatal(err)
			}
			var modelCalls atomic.Int32
			llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if modelCalls.Add(1) != 1 {
					w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`))
					return
				}
				var req struct {
					Tools []ai.Tool `json:"tools"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if len(req.Tools) != 1 || req.Tools[0].Function.Name != inst.ID+"__removed" {
					t.Errorf("advertised tools = %+v", req.Tools)
				}
				// The request is in flight, but the installation changes before the
				// model returns its stale or unadvertised tool call.
				if err := db.UpdateInstallationTools(inst.ID, json.RawMessage(tc.replacement)); err != nil {
					t.Error(err)
				}
				json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{map[string]any{"id": "call", "type": "function", "function": map[string]any{"name": inst.ID + "__" + tc.responseTool, "arguments": "{}"}}}}, "finish_reason": "tool_calls"}}})
			}))
			defer llm.Close()
			for key, value := range map[string]string{"ai.api_key": "test", "ai.base_url": llm.URL, "ai.model": "test"} {
				if err := db.SetConfig(key, value); err != nil {
					t.Fatal(err)
				}
			}
			p := &toolsReplyProvider{}
			s := &AI{Store: db, AppDisp: appdelivery.NewDispatcher(db)}
			defer s.AppDisp.Close()
			s.reply(Delivery{BotDBID: bot.ID, Provider: p, Message: provider.InboundMessage{Sender: "user"}, Content: "run the tool", MsgType: "text"})
			if got := appCalls.Load(); got != 0 {
				t.Errorf("changed tool invoked app %d times", got)
			}
			if modelCalls.Load() != 2 {
				t.Errorf("completion calls = %d, want 2", modelCalls.Load())
			}
			if len(p.sent) == 0 || p.sent[len(p.sent)-1].Text != "done" {
				t.Errorf("final reply = %+v", p.sent)
			}
		})
	}
}

func TestExecuteToolCallRequiresEffectiveTool(t *testing.T) {
	for _, tc := range []struct {
		name, tools, requested string
		override               bool
		wantCalls              int32
	}{
		{"explicit empty", `[]`, "removed", true, 0},
		{"replacement excludes shared", `[{"name":"private"}]`, "removed", true, 0},
		{"unknown tool", `[{"name":"private"}]`, "unknown", true, 0},
		{"allowed override", `[{"name":"private"}]`, "private", true, 1},
		{"inherited shared", `[]`, "removed", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var envelope struct {
					Event struct {
						Data struct {
							Command string `json:"command"`
						} `json:"data"`
					} `json:"event"`
				}
				if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
					t.Error(err)
				}
				if envelope.Event.Data.Command != tc.requested {
					t.Errorf("command = %q", envelope.Event.Data.Command)
				}
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"reply":"executed"}`))
			}))
			defer webhook.Close()
			t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", strings.TrimPrefix(webhook.URL, "http://"))
			s := memstore.New()
			s.AddApp(&store.App{ID: "app", Tools: json.RawMessage(`[{"name":"removed"}]`)})
			s.AddInstallation(&store.AppInstallation{ID: "inst", AppID: "app", BotID: "bot", Enabled: true, Tools: json.RawMessage(tc.tools), ToolsOverride: tc.override, AppWebhookURL: webhook.URL})
			a := &AI{Store: s, AppDisp: appdelivery.NewDispatcher(s)}
			defer a.AppDisp.Close()
			result := a.executeToolCall(context.Background(), Delivery{BotDBID: "bot"}, ai.ToolCallRequest{ID: "call", Name: "inst__" + tc.requested, Arguments: json.RawMessage(`{}`)}, nil)
			if calls.Load() != tc.wantCalls {
				t.Errorf("webhook calls = %d, want %d", calls.Load(), tc.wantCalls)
			}
			if tc.wantCalls == 1 && result.Content != "executed" {
				t.Errorf("tool result = %q", result.Content)
			}
			if tc.wantCalls == 0 && result.Content == "executed" {
				t.Error("removed tool reported execution")
			}
		})
	}
}

func TestCollectTools_InstallationOverrides(t *testing.T) {
	s := memstore.New()
	s.AddApp(&store.App{ID: "app", Tools: json.RawMessage(`[{"name":"shared"}]`)})
	for _, inst := range []store.AppInstallation{
		{ID: "default", AppID: "app", BotID: "bot", Enabled: true, Tools: json.RawMessage(`[]`)},
		{ID: "legacy", AppID: "app", BotID: "bot", Enabled: true},
		{ID: "custom", AppID: "app", BotID: "bot", Enabled: true, ToolsOverride: true, Tools: json.RawMessage(`[{"name":"private"}]`)},
		{ID: "empty", AppID: "app", BotID: "bot", Enabled: true},
		{ID: "disabled", AppID: "app", BotID: "bot", Enabled: false},
		{ID: "other-bot", AppID: "app", BotID: "other", Enabled: true},
	} {
		s.AddInstallation(&inst)
	}
	if err := s.UpdateInstallationTools("empty", json.RawMessage(`[]`)); err != nil {
		t.Fatal(err)
	}
	ai := &AI{Store: s, AppDisp: appdelivery.NewDispatcher(s)}
	defer ai.AppDisp.Close()
	var names []string
	for _, tool := range ai.collectTools("bot") {
		names = append(names, tool.Function.Name)
	}
	sort.Strings(names)
	want := []string{"custom__private", "default__shared", "legacy__shared"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("AI tools = %v, want %v", names, want)
	}
}
