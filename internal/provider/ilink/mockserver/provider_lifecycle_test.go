package mockserver

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
)

func TestProviderStopJoinsPollingCallbacks(t *testing.T) {
	for _, stage := range []string{"message", "sync", "session expired"} {
		t.Run(stage, func(t *testing.T) {
			p := NewProvider()
			entered, release := make(chan struct{}), make(chan struct{})
			releaseCallback := sync.OnceFunc(func() { close(release) })
			defer func() { releaseCallback(); p.Stop() }()
			block := func() { p.Status(); close(entered); <-release }
			opts := provider.StartOptions{Credentials: MockCredentials()}
			switch stage {
			case "message":
				opts.OnMessage = func(provider.InboundMessage) { block() }
			case "sync":
				opts.OnSyncUpdate = func(json.RawMessage) { block() }
			case "session expired":
				opts.OnStatus = func(status string) {
					if status == "session_expired" {
						block()
					}
				}
			}
			if err := p.Start(context.Background(), opts); err != nil {
				t.Fatal(err)
			}
			if stage == "session expired" {
				p.Engine().ExpireSession()
			} else {
				p.Engine().InjectInbound(InboundRequest{Sender: "local-test-user", Text: "finish callback before stopping"})
			}
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("polling callback did not begin")
			}
			stopped := make(chan struct{})
			go func() { p.Stop(); close(stopped) }()
			select {
			case <-stopped:
				t.Fatal("Stop returned before polling callback completed")
			case <-time.After(30 * time.Millisecond):
			}
			releaseCallback()
			select {
			case <-stopped:
			case <-time.After(3 * time.Second):
				t.Fatal("Stop did not join polling loop")
			}
			if p.Status() != "disconnected" {
				t.Fatalf("final status = %s", p.Status())
			}
		})
	}
}

func TestProviderLifecycleRestart(t *testing.T) {
	p := NewProvider()
	defer p.Stop()
	p.Stop()
	for generation := 0; generation < 2; generation++ {
		received := make(chan struct{}, 1)
		opts := provider.StartOptions{Credentials: MockCredentials(), OnMessage: func(provider.InboundMessage) { received <- struct{}{} }}
		if err := p.Start(context.Background(), opts); err != nil {
			t.Fatal(err)
		}
		if err := p.Start(context.Background(), opts); err == nil {
			t.Fatal("second Start replaced an active polling loop")
		}
		p.Engine().InjectInbound(InboundRequest{Sender: "local-user", Text: "restarted"})
		select {
		case <-received:
		case <-time.After(3 * time.Second):
			t.Fatal("restarted provider did not deliver")
		}
		p.Stop()
		p.Stop()
		if p.Status() != "disconnected" {
			t.Fatalf("final status = %s", p.Status())
		}
	}
}
