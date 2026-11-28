package bot

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/provider/ilink/mockserver"
	"github.com/openilink/openilink-hub/internal/relay"
	"github.com/openilink/openilink-hub/internal/storage"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type shutdownMediaProvider struct {
	*mockserver.Provider
	entered chan struct{}
	release chan struct{}
}

func (p *shutdownMediaProvider) DownloadMedia(context.Context, *provider.Media) ([]byte, error) {
	close(p.entered)
	<-p.release
	return []byte("media during stop"), nil
}

func TestStopBotJoinsMediaBeforeReturning(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "shutdown.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	user, err := db.CreateUser("shutdown-user", "Shutdown")
	if err != nil {
		t.Fatal(err)
	}
	p := &shutdownMediaProvider{Provider: mockserver.NewProvider(), entered: make(chan struct{}), release: make(chan struct{})}
	provider.Register("shutdown-media", func() provider.Provider { return p })
	bot, err := db.CreateBot(user.ID, "Shutdown", "shutdown-media", "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	files, err := storage.NewFS(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(db, relay.NewHub(nil), nil, files, "http://localhost")
	defer mgr.StopAll()
	if err := mgr.StartBot(context.Background(), bot); err != nil {
		t.Fatal(err)
	}
	p.Engine().InjectInbound(mockserver.InboundRequest{Sender: "sender", Items: []mockserver.ItemRequest{{Type: "image", Data: []byte("image")}}})
	select {
	case <-p.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("media download did not start")
	}
	done := make(chan struct{})
	go func() { mgr.StopBot(bot.ID); close(done) }()
	released := false
	defer func() {
		if !released {
			close(p.release)
		}
		<-done
	}()
	// Map access must remain available while shutdown waits for worker cleanup.
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, active := mgr.GetInstance(bot.ID)
		if !active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stopping instance remains available")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-done:
		t.Fatal("StopBot returned while its media worker can still write to the database")
	default:
	}
	close(p.release)
	released = true
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("StopBot did not join released worker")
	}
	saved, err := db.GetBot(bot.ID)
	if err != nil || saved.Status != "disconnected" {
		t.Fatalf("persisted stopped status: bot=%+v error=%v", saved, err)
	}
}
