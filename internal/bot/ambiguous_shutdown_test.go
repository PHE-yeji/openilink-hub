package bot

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	appdelivery "github.com/openilink/openilink-hub/internal/app"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/memstore"
)

type ambiguousShutdownProvider struct {
	fakeProvider
	entered chan provider.OutboundMessage
	release chan struct{}
}

func (p *ambiguousShutdownProvider) Send(ctx context.Context, msg provider.OutboundMessage) (string, error) {
	p.entered <- msg
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-p.release:
		return "", context.Canceled
	}
}

func TestAmbiguousCommandReplyCanceledByStop(t *testing.T) {
	s := memstore.New()
	s.AddApp(&store.App{ID: "app", Tools: json.RawMessage(`[{"name":"run","command":"run"}]`)})
	for _, id := range []string{"work", "personal"} {
		s.AddInstallation(&store.AppInstallation{ID: id, AppID: "app", BotID: "bot", Handle: id, Enabled: true})
	}
	p := &ambiguousShutdownProvider{entered: make(chan provider.OutboundMessage, 1), release: make(chan struct{})}
	inst := NewInstance("bot", p)
	m := newTestManager(s, appdelivery.NewWSHub())
	defer m.appDisp.Close()
	stopped := make(chan struct{})
	defer func() { close(p.release); inst.Stop(); <-stopped }()
	tracer, root := newTestTracer("bot")
	msg, processed := textMessage("alice", "/run")
	msg.ContextToken = "alice-trigger-token"
	inst.goWork(func() { m.deliverToApps(inst, msg, processed, tracer, root) })
	select {
	case sent := <-p.entered:
		if sent.Recipient != "alice" || sent.ContextToken != msg.ContextToken {
			t.Errorf("guidance used wrong sender context: %+v", sent)
		}
	case <-time.After(time.Second):
		// Ensure the deferred cleanup can complete even if delivery never starts.
		close(stopped)
		t.Fatal("ambiguous command guidance did not start")
	}
	go func() { inst.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("Stop did not cancel and join the ambiguous command reply")
	}
}
