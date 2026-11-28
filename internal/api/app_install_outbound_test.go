package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/store"
)

func TestInstallationOutboundPolicy(t *testing.T) {
	for _, action := range []string{"notify", "auto-verify", "manual-verify"} {
		for _, allowed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/allow=%v", action, allowed), func(t *testing.T) {
				env := setupTestEnv(t)
				app := createTestApp(t, env.store, env.user.ID, "policy", "policy", nil)
				var calls atomic.Int32
				var credentials atomic.Bool
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					var body map[string]string
					// v is numeric; decode only the relevant credential/challenge fields.
					var payload struct {
						AppToken      string `json:"app_token"`
						WebhookSecret string `json:"webhook_secret"`
						Challenge     string `json:"challenge"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Errorf("decode: %v", err)
					}
					credentials.Store(payload.AppToken == "private-token" && payload.WebhookSecret == "private-secret")
					body = map[string]string{"challenge": payload.Challenge}
					json.NewEncoder(w).Encode(body)
				}))
				defer srv.Close()
				allow := ""
				if allowed {
					allow = strings.TrimPrefix(srv.URL, "http://")
				}
				t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", allow)
				if err := env.store.UpdateAppWebhookURL(app.ID, srv.URL); err != nil {
					t.Fatal(err)
				}
				s := &Server{Store: env.store, Config: &config.Config{RPOrigin: "https://hub.example"}}
				switch action {
				case "notify":
					app.OAuthRedirectURL, app.WebhookSecret = srv.URL, "private-secret"
					s.notifyAppInstalled(app, &store.AppInstallation{ID: "inst", AppToken: "private-token"})
				case "auto-verify":
					s.autoVerifyURL(app.ID, srv.URL)
				case "manual-verify":
					resp := doJSON(t, env.ts, "POST", "/api/apps/"+app.ID+"/verify-url", nil, withCookie(env.cookie))
					defer resp.Body.Close()
					want := http.StatusUnprocessableEntity
					if allowed {
						want = http.StatusOK
					}
					if resp.StatusCode != want {
						t.Errorf("status=%d want=%d", resp.StatusCode, want)
					}
				}
				wantCalls := int32(0)
				if allowed {
					wantCalls = 1
				}
				if calls.Load() != wantCalls {
					t.Fatalf("private endpoint calls=%d want=%d", calls.Load(), wantCalls)
				}
				if allowed && action == "notify" && !credentials.Load() {
					t.Error("trusted callback did not receive installation credentials")
				}
				if action != "notify" {
					got, err := env.store.GetApp(app.ID)
					if err != nil {
						t.Fatal(err)
					}
					if got.WebhookVerified != allowed {
						t.Errorf("verified=%v want=%v", got.WebhookVerified, allowed)
					}
				}
			})
		}
	}
}

func TestInstallationCredentialsAreNotRedirected(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var reached atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1) }))
			defer target.Close()
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, status) }))
			defer source.Close()
			t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", strings.TrimPrefix(source.URL, "http://")+","+strings.TrimPrefix(target.URL, "http://"))
			s := &Server{Config: &config.Config{RPOrigin: "https://hub.example"}}
			s.notifyAppInstalled(&store.App{OAuthRedirectURL: source.URL, WebhookSecret: "private-secret"}, &store.AppInstallation{AppToken: "private-token"})
			if reached.Load() != 0 {
				t.Fatalf("credentials replayed to redirect target: requests=%d", reached.Load())
			}
		})
	}
}

func TestInstallationCallbackDoesNotAuthorizeReturnedPrivateWebhook(t *testing.T) {
	env := setupTestEnv(t)
	app := createTestApp(t, env.store, env.user.ID, "returned-url", "returned-url", nil)
	var webhookCalls atomic.Int32
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { webhookCalls.Add(1) }))
	defer webhook.Close()
	callback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"webhook_url": webhook.URL})
	}))
	defer callback.Close()
	// Trust only the credential recipient, not the separately returned URL.
	t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", strings.TrimPrefix(callback.URL, "http://"))
	app.OAuthRedirectURL = callback.URL
	s := &Server{Store: env.store, Config: &config.Config{RPOrigin: "https://hub.example"}}
	s.notifyAppInstalled(app, &store.AppInstallation{ID: "inst", AppToken: "private-token"})
	if webhookCalls.Load() != 0 {
		t.Fatalf("callback response authorized a private webhook: calls=%d", webhookCalls.Load())
	}
	got, err := env.store.GetApp(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WebhookURL != webhook.URL || got.WebhookVerified {
		t.Fatalf("returned webhook should be stored but unverified: %+v", got)
	}
}
