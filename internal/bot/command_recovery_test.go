package bot

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	appdelivery "github.com/openilink/openilink-hub/internal/app"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type recoveryReplyProvider struct {
	fakeProvider
	sent []provider.OutboundMessage
}

func (p *recoveryReplyProvider) Send(_ context.Context, msg provider.OutboundMessage) (string, error) {
	p.sent = append(p.sent, msg)
	return "sent", nil
}

func TestRecoverAmbiguousCommandsUsesSenderContext(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	u, err := db.CreateUser("author", "Author")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "Bot", "test", "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.CreateApp(&store.App{OwnerID: u.ID, Name: "Tools", Slug: "recovery-tools", Tools: json.RawMessage(`[{"name":"run","command":"run"}]`)})
	if err != nil {
		t.Fatal(err)
	}
	hub := appdelivery.NewWSHub()
	var actions []chan []byte
	for _, handle := range []string{"work", "personal"} {
		i, err := db.InstallApp(a.ID, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.UpdateInstallation(i.ID, handle, i.Config, i.Scopes, true); err != nil {
			t.Fatal(err)
		}
		ch := make(chan []byte, 4)
		actions = append(actions, ch)
		hub.Register(i.ID, &appdelivery.WSConn{InstID: i.ID, BotID: b.ID, Send: ch})
	}
	for _, sender := range []string{"alice", "bob"} {
		if _, err := db.SaveMessage(&store.Message{BotID: b.ID, Direction: "inbound", FromUserID: sender, ContextToken: "token-" + sender, MessageState: 2, ItemList: json.RawMessage(`[{"type":"text","text":"/run"}]`)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := db.GetLatestContextToken(b.ID); got != "token-bob" {
		t.Fatalf("latest context = %q", got)
	}
	p := &recoveryReplyProvider{}
	m := NewManager(db, nil, nil, nil, "")
	m.SetAppWSHub(hub)
	m.recoverUnprocessed(&Instance{DBID: b.ID, Provider: p})
	if len(p.sent) != 2 {
		t.Fatalf("guidance replies = %d, want 2", len(p.sent))
	}
	for index, sender := range []string{"alice", "bob"} {
		if p.sent[index].Recipient != sender || p.sent[index].ContextToken != "token-"+sender {
			t.Errorf("reply %d recipient=%q token=%q, want %s's own context", index, p.sent[index].Recipient, p.sent[index].ContextToken, sender)
		}
	}
	for _, ch := range actions {
		if len(ch) != 0 {
			t.Errorf("ambiguous recovery invoked an app %d times", len(ch))
		}
	}
}
