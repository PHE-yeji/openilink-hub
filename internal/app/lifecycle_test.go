package app

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
)

func TestDispatcherCloseCancelsAndJoinsRetries(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	original := retryDelays
	retryDelays = []time.Duration{0, 20 * time.Millisecond, 20 * time.Millisecond}
	defer func() { retryDelays = original }()
	d := newTestDispatcher(&mockLogDB{}, server.Client())
	d.DeliverWithRetry(&store.AppInstallation{ID: "shutdown", AppWebhookURL: server.URL}, NewEvent("message.text", nil))
	d.Close()
	before := calls.Load()
	time.Sleep(70 * time.Millisecond)
	if got := calls.Load(); got != before || got != 1 {
		t.Fatalf("callback reached after dispatcher shutdown: before=%d after=%d", before, got)
	}
	if _, err := d.DeliverEvent(&store.AppInstallation{AppWebhookURL: server.URL}, NewEvent("message.text", nil)); err == nil {
		t.Fatal("closed dispatcher accepted another event")
	}
}
