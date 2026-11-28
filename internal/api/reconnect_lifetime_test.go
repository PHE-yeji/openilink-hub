package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/relay"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func TestReconnectSurvivesHTTPResponse(t *testing.T) {
	for _, failStart := range []bool{false, true} {
		name := "lifetime"
		if failStart {
			name = "start-error"
		}
		t.Run(name, func(t *testing.T) {
			db, err := sqlite.Open(filepath.Join(t.TempDir(), "reconnect.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			u, err := db.CreateUser("reconnect-user", "Reconnect")
			if err != nil {
				t.Fatal(err)
			}
			b, err := db.CreateBot(u.ID, "Reconnect", "ilink", "mock-bot", json.RawMessage(`{"bot_token":"mock-token","base_url":"https://mock.invalid"}`))
			if err != nil {
				t.Fatal(err)
			}
			session, err := auth.CreateSession(db, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			entered, canceled := make(chan struct{}), make(chan struct{})
			originalTransport := http.DefaultTransport
			http.DefaultTransport = rebindRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "mock.invalid" {
					return nil, errors.New("unexpected outbound request blocked")
				}
				close(entered)
				<-r.Context().Done()
				close(canceled)
				return nil, r.Context().Err()
			})
			t.Cleanup(func() { http.DefaultTransport = originalTransport })
			mgr := bot.NewManager(db, relay.NewHub(nil), nil, nil, "")
			t.Cleanup(mgr.StopAll)
			if failStart {
				mgr.StopAll()
			}
			s := &Server{Store: db, BotManager: mgr}
			requestCanceled := make(chan struct{})
			ts := httptest.NewServer(auth.Middleware(db)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				go func() { <-r.Context().Done(); close(requestCanceled) }()
				r.SetPathValue("id", b.ID)
				s.handleReconnect(w, r)
				if !failStart {
					select {
					case <-entered:
					case <-time.After(3 * time.Second):
					}
				}
			})))
			t.Cleanup(ts.Close)
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ts.URL, nil)
			req.AddCookie(&http.Cookie{Name: "session", Value: session})
			client := ts.Client()
			client.Transport = originalTransport
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if failStart {
				if resp.StatusCode != http.StatusInternalServerError {
					t.Fatalf("StartBot failure returned HTTP %d", resp.StatusCode)
				}
				saved, err := db.GetBot(b.ID)
				if err != nil {
					t.Fatal(err)
				}
				if saved.Status == "connected" {
					t.Fatal("failed reconnect left database falsely connected")
				}
				return
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("reconnect returned HTTP %d", resp.StatusCode)
			}
			select {
			case <-requestCanceled:
			case <-time.After(3 * time.Second):
				t.Fatal("real HTTP request context was not canceled")
			}
			select {
			case <-canceled:
				t.Fatal("HTTP response canceled the reconnected monitor")
			case <-time.After(100 * time.Millisecond):
			}
			inst, ok := mgr.GetInstance(b.ID)
			if !ok || inst.Status() != "connected" {
				t.Fatal("reconnected instance is not running")
			}
			mgr.StopBot(b.ID)
			select {
			case <-canceled:
			case <-time.After(3 * time.Second):
				t.Fatal("StopBot did not cancel the independent monitor")
			}
		})
	}
}
