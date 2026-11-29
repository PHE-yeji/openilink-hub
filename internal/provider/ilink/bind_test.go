package ilink

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/openilink/openilink-sdk-go"
)

// Keep the real SDK JSON boundary; replace only the external HTTP exchange.
func bindFixture(t *testing.T, responses []string, hosts *[]string) string {
	t.Helper()
	client := sdk.NewClient("", sdk.WithHTTPClient(newlineHTTPDoer(func(r *http.Request) (*http.Response, error) {
		*hosts = append(*hosts, r.URL.Host)
		if r.URL.Scheme != "https" {
			t.Errorf("QR request scheme = %q", r.URL.Scheme)
		}
		if len(responses) == 0 {
			t.Fatal("unexpected extra QR request")
		}
		body := responses[0]
		responses = responses[1:]
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})))
	id := t.Name()
	PendingBinds.Lock()
	PendingBinds.M[id] = &bindEntry{client: client, qrCode: "test-qr", UserID: "test-user"}
	PendingBinds.Unlock()
	t.Cleanup(func() {
		PendingBinds.Lock()
		delete(PendingBinds.M, id)
		PendingBinds.Unlock()
	})
	return id
}

func TestBindFollowsQRRedirect(t *testing.T) {
	var hosts []string
	id := bindFixture(t, []string{
		`{"status":"scaned_but_redirect","redirect_host":"other.weixin.qq.com"}`,
		`{"status":"confirmed","bot_token":"test-token","ilink_bot_id":"test-bot","ilink_user_id":"test-user","baseurl":"https://other.weixin.qq.com"}`,
	}, &hosts)
	result, err := PollBind(context.Background(), id)
	if err != nil || result.Status != "scanned" {
		t.Fatalf("redirect must report scanned: result=%+v err=%v", result, err)
	}
	result, err = PollBind(context.Background(), id)
	if err != nil || result.Status != "confirmed" {
		t.Fatalf("confirmation failed: result=%+v err=%v", result, err)
	}
	var creds Credentials
	if err := json.Unmarshal(result.Credentials, &creds); err != nil || creds.BotID != "test-bot" || creds.ILinkUserID != "test-user" {
		t.Fatalf("missing confirmed credentials: %v", err)
	}
	if strings.Join(hosts, ",") != "ilinkai.weixin.qq.com,other.weixin.qq.com" {
		t.Errorf("polling hosts = %v", hosts)
	}
	if _, err := PollBind(context.Background(), id); err != nil || len(hosts) != 2 {
		t.Fatalf("confirmation cache opened another network request: %v", err)
	}
}

func TestBindRefreshUsesQRServiceAfterRedirect(t *testing.T) {
	var hosts []string
	id := bindFixture(t, []string{
		`{"status":"scaned_but_redirect","redirect_host":"other.weixin.qq.com"}`,
		`{"status":"expired"}`,
		`{"qrcode":"new-test-qr","qrcode_img_content":"test-image"}`,
		`{"status":"wait"}`,
	}, &hosts)
	for _, want := range []string{"scanned", "expired", "wait"} {
		result, err := PollBind(context.Background(), id)
		if err != nil || result.Status != want {
			t.Fatalf("status: want=%s result=%+v err=%v", want, result, err)
		}
		if want == "expired" && result.QRURL != "test-image" {
			t.Fatal("refreshed QR missing")
		}
	}
	if strings.Join(hosts, ",") != "ilinkai.weixin.qq.com,other.weixin.qq.com,ilinkai.weixin.qq.com,ilinkai.weixin.qq.com" {
		t.Errorf("refresh/poll hosts = %v", hosts)
	}
}

func TestBindRejectsInvalidQRRedirect(t *testing.T) {
	for _, host := range []string{"", "127.0.0.1", "evil.example", "evilweixin.qq.com", "other.weixin.qq.com.evil.example", "other.weixin.qq.com/path", "other.weixin.qq.com:8443", "user@other.weixin.qq.com", "https://other.weixin.qq.com"} {
		t.Run(host, func(t *testing.T) {
			var hosts []string
			body, _ := json.Marshal(map[string]string{"status": "scaned_but_redirect", "redirect_host": host})
			id := bindFixture(t, []string{string(body)}, &hosts)
			if _, err := PollBind(context.Background(), id); err == nil {
				t.Fatal("invalid redirect must fail instead of polling indefinitely")
			}
		})
	}
}
