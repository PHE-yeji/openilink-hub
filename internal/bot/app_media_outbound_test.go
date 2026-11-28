package bot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	appdelivery "github.com/openilink/openilink-hub/internal/app"
	"github.com/openilink/openilink-hub/internal/store/memstore"
)

func TestAppReplyMediaOutboundPolicy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		allowed  bool
		status   int
		wantSent bool
	}{
		{"default blocks loopback", false, 200, false},
		{"operator permits loopback", true, 200, true},
		{"non-success is not sent as media", true, 404, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reached atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached.Add(1)
				w.WriteHeader(tc.status)
				w.Write([]byte("media"))
			}))
			defer srv.Close()
			allow := ""
			if tc.allowed {
				allow = strings.TrimPrefix(srv.URL, "http://")
			}
			t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", allow)
			m := newTestManager(memstore.New(), nil)
			fp := &fakeProvider{}
			m.sendAppMedia(context.Background(), &Instance{DBID: "bot", Provider: fp}, "recipient", "", &appdelivery.DeliveryResult{ReplyType: "file", ReplyURL: srv.URL})
			if (reached.Load() > 0) != tc.allowed {
				t.Errorf("private endpoint requests=%d", reached.Load())
			}
			if (fp.sentTo != "") != tc.wantSent {
				t.Errorf("media sent=%v want=%v", fp.sentTo != "", tc.wantSent)
			}
		})
	}
}
