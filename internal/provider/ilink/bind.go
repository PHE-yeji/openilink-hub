package ilink

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
	ilinkSDK "github.com/openilink/openilink-sdk-go"
)

// PendingBinds tracks in-flight QR bind sessions.
var PendingBinds = struct {
	sync.Mutex
	M map[string]*bindEntry
}{M: make(map[string]*bindEntry)}

type bindEntry struct {
	client      *ilinkSDK.Client
	qrCode      string
	pollBaseURL string
	lastStatus  string
	UserID      string
	result      *provider.BindPollResult // cached terminal result for reconnecting clients
}

// StartBind initiates a QR code bind flow.
func StartBind(ctx context.Context, userID string) (sessionID, qrURL string, err error) {
	client := ilinkSDK.NewClient("")
	qr, err := client.FetchQRCode(ctx)
	if err != nil {
		return "", "", fmt.Errorf("fetch qr: %w", err)
	}

	sessionID = fmt.Sprintf("bind-%s-%d", userID[:8], time.Now().UnixMilli())

	PendingBinds.Lock()
	PendingBinds.M[sessionID] = &bindEntry{
		client: client,
		qrCode: qr.QRCode,
		UserID: userID,
	}
	PendingBinds.Unlock()

	return sessionID, qr.QRCodeImgContent, nil
}

// PollBind checks the QR status. Returns a BindPollResult.
// On "confirmed", the result is cached so reconnecting clients can retrieve it.
func PollBind(ctx context.Context, sessionID string) (*provider.BindPollResult, error) {
	PendingBinds.Lock()
	entry, ok := PendingBinds.M[sessionID]
	if ok && entry.result != nil {
		r := entry.result
		PendingBinds.Unlock()
		return r, nil
	}
	var qrCode, pollBaseURL string
	if ok {
		qrCode, pollBaseURL = entry.qrCode, entry.pollBaseURL
	}
	PendingBinds.Unlock()
	if !ok {
		return nil, fmt.Errorf("session not found")
	}
	status, err := entry.client.PollQRStatus(ctx, qrCode, pollBaseURL)
	if err != nil {
		return nil, err
	}
	PendingBinds.Lock()
	changed := status.Status != entry.lastStatus
	entry.lastStatus = status.Status
	PendingBinds.Unlock()
	if changed {
		// Do not log QR codes, tokens or provider response bodies.
		slog.Info("ilink QR status", "status", status.Status)
	}

	switch status.Status {
	case "wait":
		return &provider.BindPollResult{Status: "wait"}, nil
	case "scaned":
		return &provider.BindPollResult{Status: "scanned"}, nil
	case "scaned_but_redirect":
		// The QR service can hand polling to a regional WeChat endpoint.
		// Keep the QR-fetch client on the original service for future refreshes.
		u, err := url.Parse("https://" + status.RedirectHost)
		if err != nil || u.Host == "" || u.Host != status.RedirectHost || u.User != nil ||
			u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" ||
			!strings.HasSuffix(strings.ToLower(u.Hostname()), ".weixin.qq.com") {
			return nil, fmt.Errorf("invalid QR polling redirect host")
		}
		PendingBinds.Lock()
		entry.pollBaseURL = u.String()
		PendingBinds.Unlock()
		return &provider.BindPollResult{Status: "scanned"}, nil
	case "expired":
		// Refresh QR
		newQR, err := entry.client.FetchQRCode(ctx)
		if err != nil {
			return nil, fmt.Errorf("refresh qr: %w", err)
		}
		PendingBinds.Lock()
		entry.qrCode = newQR.QRCode
		entry.pollBaseURL = ""
		PendingBinds.Unlock()
		return &provider.BindPollResult{Status: "expired", QRURL: newQR.QRCodeImgContent}, nil
	case "confirmed":
		if status.ILinkBotID == "" {
			return nil, fmt.Errorf("no bot ID in confirmed status")
		}
		entry.client.SetToken(status.BotToken)
		if status.BaseURL != "" {
			entry.client.SetBaseURL(status.BaseURL)
		}

		creds := Credentials{
			BotID:       status.ILinkBotID,
			BotToken:    status.BotToken,
			BaseURL:     status.BaseURL,
			ILinkUserID: status.ILinkUserID,
		}
		credsJSON, _ := json.Marshal(creds)

		result := &provider.BindPollResult{Status: "confirmed", Credentials: credsJSON}

		// Cache the result under lock — reconnecting clients need it.
		// Schedule cleanup after 60s to avoid leaking memory.
		PendingBinds.Lock()
		entry.result = result
		PendingBinds.Unlock()
		go func() {
			time.Sleep(60 * time.Second)
			PendingBinds.Lock()
			delete(PendingBinds.M, sessionID)
			PendingBinds.Unlock()
		}()

		return result, nil
	default:
		return &provider.BindPollResult{Status: status.Status}, nil
	}
}
