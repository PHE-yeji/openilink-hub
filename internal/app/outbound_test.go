package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
)

func TestDispatcherBlocksPrivateWebhookByDefault(t *testing.T) {
	t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", "")
	var reached atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	d := NewDispatcher(nil)
	d.dbLog = &mockLogDB{}
	_, err := d.DeliverEvent(&store.AppInstallation{ID: "inst", AppWebhookURL: srv.URL}, NewEvent("test", nil))
	if err == nil || reached.Load() != 0 {
		t.Fatalf("private webhook must be blocked: err=%v reached=%d", err, reached.Load())
	}
}

func TestDispatcherDoesNotReplaySignedBodyOnRedirect(t *testing.T) {
	var reached atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", strings.TrimPrefix(source.URL, "http://")+","+strings.TrimPrefix(target.URL, "http://"))
	d := NewDispatcher(nil)
	d.dbLog = &mockLogDB{}
	result, err := d.DeliverEvent(&store.AppInstallation{ID: "inst", AppWebhookURL: source.URL, AppWebhookSecret: "secret"}, NewEvent("test", map[string]string{"private": "sensitive-body"}))
	if err == nil || result == nil || result.StatusCode != http.StatusTemporaryRedirect || reached.Load() != 0 {
		t.Fatalf("redirect must return failure without replay: result=%+v err=%v target requests=%d", result, err, reached.Load())
	}
}
