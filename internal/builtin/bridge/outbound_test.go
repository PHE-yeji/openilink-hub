package bridge

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openilink/openilink-hub/internal/app"
	"github.com/openilink/openilink-hub/internal/store"
)

func bridgeInstallation(target string) *store.AppInstallation {
	config, _ := json.Marshal(map[string]string{"forward_url": target})
	return &store.AppInstallation{ID: "inst", BotID: "bot", Config: config, AppWebhookSecret: "private-signing-secret"}
}

func TestBridgeBlocksPrivateForwardByDefault(t *testing.T) {
	t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", "")
	var reached atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1); w.WriteHeader(200) }))
	defer srv.Close()
	err := (&Handler{}).HandleEvent(bridgeInstallation(srv.URL), app.NewEvent("message.text", map[string]string{"content": "sensitive-event"}))
	if err == nil || reached.Load() != 0 {
		t.Fatalf("private bridge forwarding must be blocked: err=%v requests=%d", err, reached.Load())
	}
}

func TestBridgeOperatorAllowlistExactPort(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		t.Run(map[bool]string{false: "different endpoint", true: "exact endpoint"}[allowed], func(t *testing.T) {
			var received atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				received.Store(r.Header.Get("X-Signature") != "" && strings.Contains(string(body), "sensitive-event"))
				w.WriteHeader(200)
			}))
			defer srv.Close()
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
			defer other.Close()
			allowURL := other.URL
			if allowed {
				allowURL = srv.URL
			}
			t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", strings.TrimPrefix(allowURL, "http://"))
			err := (&Handler{}).HandleEvent(bridgeInstallation(srv.URL), app.NewEvent("message.text", map[string]string{"content": "sensitive-event"}))
			if (err == nil) != allowed || received.Load() != allowed {
				t.Fatalf("allow=%v err=%v signed event received=%v", allowed, err, received.Load())
			}
		})
	}
}

func TestBridgeDoesNotRedirectSignedEvents(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var reached atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1); w.WriteHeader(200) }))
			defer target.Close()
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, status) }))
			defer source.Close()
			// The member-chosen redirect target has no operator approval.
			t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", strings.TrimPrefix(source.URL, "http://"))
			err := (&Handler{}).HandleEvent(bridgeInstallation(source.URL), app.NewEvent("message.text", map[string]string{"content": "sensitive-event"}))
			if err == nil || reached.Load() != 0 {
				t.Fatalf("signed event redirect must fail without replay: err=%v target requests=%d", err, reached.Load())
			}
			if !strings.Contains(err.Error(), http.StatusText(status)) && !strings.Contains(err.Error(), fmt.Sprint(status)) {
				t.Fatalf("redirect status not surfaced: %v", err)
			}
		})
	}
}
