package ilink

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
)

func TestProviderStopJoinsLongpollFinalCallback(t *testing.T) {
	pollEntered, pollCanceled := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(pollEntered)
		<-r.Context().Done()
		close(pollCanceled)
	}))
	defer server.Close()
	callbackEntered, release := make(chan struct{}), make(chan struct{})
	releaseCallback := sync.OnceFunc(func() { close(release) })
	p := &Provider{}
	defer func() { releaseCallback(); p.Stop() }()
	credentials, err := json.Marshal(Credentials{BotToken: "local-test-token", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Start(context.Background(), provider.StartOptions{
		Credentials: credentials,
		OnStatus: func(status string) {
			if status == "disconnected" {
				p.Status() // callbacks may query provider state during Stop.
				close(callbackEntered)
				<-release
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-pollEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP longpoll did not start")
	}
	stopped := make(chan struct{})
	go func() { p.Stop(); close(stopped) }()
	select {
	case <-callbackEntered:
	case <-stopped:
		t.Fatal("Stop returned before final monitor callback completed")
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not cancel longpoll")
	}
	select {
	case <-stopped:
		t.Fatal("Stop returned while final callback was blocked")
	case <-time.After(30 * time.Millisecond):
	}
	// Multiple callers must join the same lifecycle, without holding a lock
	// needed by callbacks or preventing another Stop from canceling promptly.
	alsoStopped := make(chan struct{})
	go func() { p.Stop(); close(alsoStopped) }()
	select {
	case <-alsoStopped:
		t.Fatal("second Stop skipped the active callback")
	case <-time.After(30 * time.Millisecond):
	}
	releaseCallback()
	for _, finished := range []<-chan struct{}{stopped, alsoStopped, pollCanceled} {
		select {
		case <-finished:
		case <-time.After(3 * time.Second):
			t.Fatal("provider did not finish canceled monitor")
		}
	}
	if p.Status() != "disconnected" {
		t.Fatalf("final status = %s", p.Status())
	}
}

func TestProviderLifecycleRestart(t *testing.T) {
	polls := make(chan struct{}, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		polls <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()
	p := &Provider{}
	defer p.Stop()
	p.Stop() // Safe before the first start.
	credentials, err := json.Marshal(Credentials{BotToken: "local-test-token", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	for generation := 0; generation < 2; generation++ {
		opts := provider.StartOptions{Credentials: credentials}
		if err := p.Start(context.Background(), opts); err != nil {
			t.Fatal(err)
		}
		if err := p.Start(context.Background(), opts); err == nil {
			t.Fatal("second Start replaced an active monitor")
		}
		select {
		case <-polls:
		case <-time.After(3 * time.Second):
			t.Fatal("restarted monitor did not poll")
		}
		p.Stop()
		p.Stop()
		if p.Status() != "disconnected" {
			t.Fatalf("final status = %s", p.Status())
		}
	}
}
