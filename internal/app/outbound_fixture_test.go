package app

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/outbound"
)

// Local integration fixtures use the same operator opt-in as a private App.
func allowedAppTestClient(t *testing.T, serverURL string) *http.Client {
	t.Helper()
	u, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", u.Host)
	client := outbound.NewClient(5 * time.Second)
	t.Cleanup(client.CloseIdleConnections)
	return client
}
