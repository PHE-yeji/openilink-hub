package ilink

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/provider"
	sdk "github.com/openilink/openilink-sdk-go"
)

type newlineHTTPDoer func(*http.Request) (*http.Response, error)

func (f newlineHTTPDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

// Exercise the pinned SDK and Provider through their actual JSON boundary.
// The injected HTTPDoer never opens a socket or uses a real account.
func TestTextSendPreservesNewlines(t *testing.T) {
	cases := []struct{ name, text string }{
		{"LF", "first\nsecond"},
		{"paragraph", "first\n\nsecond"},
		{"CRLF", "first\r\nsecond"},
		{"literal backslash n", `first\nsecond`},
		{"edge newlines", "\nfirst\nsecond\n"},
		{"markdown and code", "# Heading\n\n- first\n- second\n```go\na := 1\nb := 2\n```"},
		{"unicode", "第一行\n第二行\n\n第三段"},
	}
	for _, mode := range []string{"SDK SendText", "SDK Push", "Provider SendText", "Provider Push"} {
		for _, c := range cases {
			t.Run(mode+"/"+c.name, func(t *testing.T) {
				calls := 0
				client := sdk.NewClient("test-token", sdk.WithBaseURL("https://offline.invalid"),
					sdk.WithHTTPClient(newlineHTTPDoer(func(r *http.Request) (*http.Response, error) {
						calls++
						if r.Method != http.MethodPost || r.URL.Path != "/ilink/bot/sendmessage" {
							t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
						}
						var req sdk.SendMessageReq
						if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
							t.Fatal(err)
						}
						if req.Msg == nil || len(req.Msg.ItemList) != 1 || req.Msg.ItemList[0].TextItem == nil {
							t.Fatalf("missing text message: %+v", req.Msg)
						}
						if got := req.Msg.ItemList[0].TextItem.Text; got != c.text {
							t.Errorf("wire text = %q, want %q", got, c.text)
						}
						if req.Msg.ToUserID != "test-user" || req.Msg.ContextToken != "test-context" {
							t.Errorf("unexpected recipient/context: %+v", req.Msg)
						}
						return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
							Body: io.NopCloser(strings.NewReader(`{"ret":0}`))}, nil
					})))
				client.SetContextToken("test-user", "test-context")
				ctx := context.Background()
				var id string
				var err error
				switch mode {
				case "SDK SendText":
					id, err = client.SendText(ctx, "test-user", c.text, "test-context")
				case "SDK Push":
					id, err = client.Push(ctx, "test-user", c.text)
				default:
					p := &Provider{client: client}
					msg := provider.OutboundMessage{Recipient: "test-user", Text: c.text}
					if mode == "Provider SendText" {
						msg.ContextToken = "test-context"
					}
					id, err = p.Send(ctx, msg)
				}
				if err != nil || id == "" || calls != 1 {
					t.Fatalf("send: id=%q err=%v HTTP calls=%d", id, err, calls)
				}
			})
		}
	}
}
