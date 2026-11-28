package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/provider"
	ilinkProvider "github.com/openilink/openilink-hub/internal/provider/ilink"
	"github.com/openilink/openilink-hub/internal/relay"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type rebindRoundTripper func(*http.Request) (*http.Response, error)

func (f rebindRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type rebindFailStore struct{ store.Store }

func (s rebindFailStore) UpdateBotCredentials(string, string, json.RawMessage) error {
	return errors.New("injected credential update failure")
}

// Exercise real handlers, SQLite, Manager and iLink Provider. Only upstream HTTP
// is mocked; no QR, polling or message request can reach a real account.
func TestRebindFreshSync(t *testing.T) {
	for _, route := range []string{"scan-login", "authenticated-bind"} {
		for _, match := range []string{"exact", "sibling"} {
			for _, failure := range []string{"none", "timeout", "start", "update"} {
				t.Run(route+"/"+match+"/"+failure, func(t *testing.T) {
					db, err := sqlite.Open(filepath.Join(t.TempDir(), "rebind.db"))
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { db.Close() })
					u, err := db.CreateUser("rebind-user", "Rebind")
					if err != nil {
						t.Fatal(err)
					}
					oldCreds := json.RawMessage(`{"bot_id":"old-bot","bot_token":"old-token","ilink_user_id":"mock-user"}`)
					b, err := db.CreateBot(u.ID, "Rebind", "ilink", "old-bot", oldCreds)
					if err != nil {
						t.Fatal(err)
					}
					if err := db.UpdateBotSyncState(b.ID, json.RawMessage(`{"sync_buf":"old-cursor"}`)); err != nil {
						t.Fatal(err)
					}
					newID := "old-bot"
					if match == "sibling" {
						newID = "new-bot"
					}
					creds, _ := json.Marshal(ilinkProvider.Credentials{BotID: newID, BotToken: "new-token", BaseURL: "https://mock.invalid", ILinkUserID: "mock-user"})
					polls := make(chan struct{ buf, token string }, 1)
					timedOut := false
					originalTransport := http.DefaultTransport
					http.DefaultTransport = rebindRoundTripper(func(r *http.Request) (*http.Response, error) {
						body := ""
						switch r.URL.Path {
						case "/ilink/bot/get_bot_qrcode":
							body = `{"qrcode":"mock-qr","qrcode_img_content":"mock-image"}`
						case "/ilink/bot/get_qrcode_status":
							data, _ := json.Marshal(map[string]string{"status": "confirmed", "ilink_bot_id": newID, "bot_token": "new-token", "ilink_user_id": "mock-user", "baseurl": "https://mock.invalid"})
							body = string(data)
						case "/ilink/bot/getupdates":
							if failure == "timeout" && !timedOut {
								timedOut = true
								return nil, context.DeadlineExceeded
							}
							var req struct {
								Buf string `json:"get_updates_buf"`
							}
							if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
								return nil, err
							}
							polls <- struct{ buf, token string }{req.Buf, r.Header.Get("Authorization")}
							<-r.Context().Done()
							return nil, r.Context().Err()
						default:
							return nil, errors.New("unexpected outbound HTTP blocked: " + r.URL.Path)
						}
						return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
					})
					t.Cleanup(func() { http.DefaultTransport = originalTransport })
					mgr := bot.NewManager(db, relay.NewHub(nil), nil, nil, "")
					t.Cleanup(mgr.StopAll)
					if failure == "start" {
						mgr.StopAll()
					}
					var st store.Store = db
					if failure == "update" {
						st = rebindFailStore{db}
					}
					s := &Server{Store: st, BotManager: mgr}
					var event map[string]any
					if route == "scan-login" {
						s.completeScanLogin(&provider.BindPollResult{Status: "confirmed", Credentials: creds}, func(kind, data string) {
							if err := json.Unmarshal([]byte(data), &event); err != nil {
								t.Fatal(err)
							}
							event["event"] = kind
						})
					} else {
						sessionID, _, err := ilinkProvider.StartBind(context.Background(), u.ID)
						if err != nil {
							t.Fatal(err)
						}
						t.Cleanup(func() {
							ilinkProvider.PendingBinds.Lock()
							delete(ilinkProvider.PendingBinds.M, sessionID)
							ilinkProvider.PendingBinds.Unlock()
						})
						ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							r.SetPathValue("sessionID", sessionID)
							s.handleBindStatus(w, r)
						}))
						t.Cleanup(ts.Close)
						ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http"), nil)
						if err != nil {
							t.Fatal(err)
						}
						defer ws.Close()
						ws.SetReadDeadline(time.Now().Add(3 * time.Second))
						if err := ws.ReadJSON(&event); err != nil {
							t.Fatal(err)
						}
					}
					if failure == "start" || failure == "update" {
						if event["event"] != "error" {
							t.Fatalf("%s failure reported success: %v", failure, event)
						}
						if failure == "start" {
							saved, err := db.GetBot(b.ID)
							if err != nil {
								t.Fatal(err)
							}
							if saved.Status == "connected" {
								t.Fatal("failed startup left database falsely connected")
							}
							if string(saved.Credentials) != string(creds) {
								t.Fatal("startup failure lost successfully updated credentials")
							}
						}
						if failure == "update" {
							saved, err := db.GetBot(b.ID)
							if err != nil {
								t.Fatal(err)
							}
							if string(saved.Credentials) != string(oldCreds) {
								t.Fatal("failed update changed credentials")
							}
						}
						return
					}
					if event["status"] != "connected" {
						t.Fatalf("bind failed: %v", event)
					}
					select {
					case poll := <-polls:
						saved, err := db.GetBot(b.ID)
						if err != nil {
							t.Fatal(err)
						}
						if string(saved.SyncState) != "{}" {
							t.Errorf("database sync was repopulated: %s", saved.SyncState)
						}
						if saved.ProviderID != newID || string(saved.Credentials) != string(creds) {
							t.Fatal("new credentials not persisted")
						}
						if poll.token != "Bearer new-token" {
							t.Fatalf("started old credentials: %q", poll.token)
						}
						if poll.buf != "" {
							t.Fatalf("first poll reused %q despite database sync_state=%s", poll.buf, saved.SyncState)
						}
					case <-time.After(3 * time.Second):
						t.Fatal("monitor did not poll")
					}
				})
			}
		}
	}
}
