package sink

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appdelivery "github.com/openilink/openilink-hub/internal/app"
)

func TestAppToolMediaOperatorAllowlist(t *testing.T) {
	// Minimal PNG signature is enough for the production content sniff.
	image := []byte("\x89PNG\r\n\x1a\nimage")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(image) }))
	defer srv.Close()
	for _, allowed := range []bool{false, true} {
		allow := ""
		if allowed {
			allow = strings.TrimPrefix(srv.URL, "http://")
		}
		t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", allow)
		images := (&AI{}).resolveToolMedia(context.Background(), "bot", &appdelivery.DeliveryResult{ReplyType: "image", ReplyURL: srv.URL})
		if (len(images) == 1) != allowed {
			t.Errorf("allow=%v images=%d", allowed, len(images))
		}
	}
}
