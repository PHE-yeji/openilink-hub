package outbound

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientRejectsPrivateAndNonGlobalAddresses(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "0.0.0.0", "224.0.0.1", "255.255.255.255", "100.64.0.1", "198.18.0.1", "192.0.2.1", "240.0.0.1", "::1", "::", "fc00::1", "fe80::1", "ff02::1", "::ffff:127.0.0.1", "2001:db8::1", "64:ff9b::a00:1"} {
		t.Run(host, func(t *testing.T) {
			var dialed atomic.Bool
			c, err := newClient(time.Second, "", net.DefaultResolver.LookupIPAddr, func(context.Context, string, string) (net.Conn, error) {
				dialed.Store(true)
				return nil, errors.New("unexpected dial")
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Get("http://" + net.JoinHostPort(host, "80"))
			if err == nil || dialed.Load() {
				t.Fatalf("blocked address reached dial: err=%v dialed=%v", err, dialed.Load())
			}
		})
	}
}

func TestClientValidatesEveryDNSAnswerAndPinsDial(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ips      []net.IPAddr
		wantDial string
	}{
		{"public IPv4", []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, "8.8.8.8:80"},
		{"public IPv6", []net.IPAddr{{IP: net.ParseIP("2606:4700:4700::1111")}}, "[2606:4700:4700::1111]:80"},
		{"private DNS", []net.IPAddr{{IP: net.ParseIP("10.0.0.1")}}, ""},
		{"mixed DNS", []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}, {IP: net.ParseIP("127.0.0.1")}}, ""},
		{"private IPv6 DNS", []net.IPAddr{{IP: net.ParseIP("::1")}}, ""},
		{"empty DNS", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookups := 0
			dialed := ""
			lookup := func(_ context.Context, host string) ([]net.IPAddr, error) {
				lookups++
				if host != "app.example" {
					t.Errorf("lookup host=%q", host)
				}
				return tc.ips, nil
			}
			c, err := newClient(time.Second, "", lookup, func(_ context.Context, _, addr string) (net.Conn, error) {
				dialed = addr
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					req, err := http.ReadRequest(bufio.NewReader(server))
					if err == nil {
						req.Body.Close()
						io.WriteString(server, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
					}
				}()
				return client, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := c.Get("http://app.example")
			if resp != nil {
				defer resp.Body.Close()
			}
			if tc.wantDial != "" && (err != nil || resp.StatusCode != 200) {
				t.Fatalf("public request failed: %v", err)
			}
			if tc.wantDial == "" && err == nil {
				t.Fatal("private/empty DNS accepted")
			}
			if lookups != 1 || dialed != tc.wantDial {
				t.Fatalf("lookups=%d dialed=%q want=%q", lookups, dialed, tc.wantDial)
			}
		})
	}
}

func TestClientRechecksDNSOnNewConnection(t *testing.T) {
	var lookups, dials atomic.Int32
	lookup := func(context.Context, string) ([]net.IPAddr, error) {
		if lookups.Add(1) == 1 {
			return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	c, err := newClient(time.Second, "", lookup, func(_ context.Context, _, address string) (net.Conn, error) {
		dials.Add(1)
		if address != "8.8.8.8:80" {
			t.Errorf("dial was not pinned: %s", address)
		}
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			req, err := http.ReadRequest(bufio.NewReader(server))
			if err == nil {
				req.Body.Close()
				io.WriteString(server, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			}
		}()
		return client, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	resp, err := c.Get("http://app.example")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
	if _, err := c.Get("http://app.example"); err == nil {
		t.Fatal("rebound private DNS answer accepted")
	}
	if lookups.Load() != 2 || dials.Load() != 1 {
		t.Fatalf("lookups=%d dials=%d", lookups.Load(), dials.Load())
	}
}

func TestClientAllowsExplicitIPv6Loopback(t *testing.T) {
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	srv.Listener.Close()
	srv.Listener = listener
	srv.Start()
	defer srv.Close()
	t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", listener.Addr().String())
	c := NewClient(time.Second)
	defer c.CloseIdleConnections()
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
}

func TestClientOperatorAllowlistExactEndpoint(t *testing.T) {
	for _, tc := range []struct {
		allow, target string
		permitted     bool
	}{
		{"APP.EXAMPLE:8080", "app.example:8080", true},
		{"app.example:8080", "app.example:8081", false},
		{"app.example:8080", "other.example:8080", false},
		{"[::1]:8080", "[::1]:8080", true},
		{"[::1]:8080", "[::1]:8081", false},
		{"127.0.0.1:8080", "127.0.0.1:8080", true},
		{"127.0.0.1:8080", "localhost:8080", false},
		{"app.example:80", "app.example", true},
		{"app.example:443", "app.example", false},
	} {
		t.Run(tc.allow+"/"+tc.target, func(t *testing.T) {
			dialed := false
			c, err := newClient(time.Second, tc.allow, func(context.Context, string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
			}, func(context.Context, string, string) (net.Conn, error) {
				dialed = true
				return nil, errors.New("test dial")
			})
			if err != nil {
				t.Fatal(err)
			}
			c.Get("http://" + tc.target)
			if dialed != tc.permitted {
				t.Fatalf("dialed=%v want=%v", dialed, tc.permitted)
			}
		})
	}
}

func TestAllowlistNeverPermitsUnspecifiedOrMulticast(t *testing.T) {
	for _, host := range []string{"0.0.0.0", "::", "224.0.0.1", "ff02::1", "::ffff:0.0.0.0", "::ffff:224.0.0.1"} {
		t.Run(host, func(t *testing.T) {
			dialed := false
			endpoint := net.JoinHostPort(host, "80")
			c, err := newClient(time.Second, endpoint, net.DefaultResolver.LookupIPAddr, func(context.Context, string, string) (net.Conn, error) {
				dialed = true
				return nil, errors.New("unexpected dial")
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Get("http://" + endpoint)
			if err == nil || dialed {
				t.Fatalf("invalid address escaped via operator allowlist: err=%v dialed=%v", err, dialed)
			}
		})
	}
}

func TestClientRejectsInvalidAllowlist(t *testing.T) {
	for _, entry := range []string{"*", "*.example:80", "example", "example:", "example:http", "example:0", "example:65536", "http://example:80", "user@example:80", "example:80/path", "example:80,", "::1:80", "[fe80::1%eth0]:80"} {
		t.Run(entry, func(t *testing.T) {
			t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", entry)
			if ValidateEnvironment() == nil {
				t.Fatal("invalid operator configuration accepted")
			}
			_, err := NewClient(time.Second).Get("http://127.0.0.1:80")
			if err == nil || !strings.Contains(err.Error(), "APP_ALLOWED_PRIVATE_HOSTS") {
				t.Fatalf("must fail closed: %v", err)
			}
		})
	}
}

func TestClientRejectsUnsafeURLs(t *testing.T) {
	for _, target := range []string{"file:///etc/passwd", "ftp://app.example/file", "http://user:secret@app.example/", "https://user@app.example/"} {
		t.Run(target, func(t *testing.T) {
			dialed := false
			c, err := newClient(time.Second, "", net.DefaultResolver.LookupIPAddr, func(context.Context, string, string) (net.Conn, error) {
				dialed = true
				return nil, errors.New("unexpected dial")
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Get(target)
			if err == nil || dialed {
				t.Fatalf("unsafe URL accepted: err=%v dialed=%v", err, dialed)
			}
		})
	}
}

type trackedRequestBody struct{ closed bool }

func (*trackedRequestBody) Read([]byte) (int, error) { return 0, io.EOF }
func (b *trackedRequestBody) Close() error           { b.closed = true; return nil }

func TestClientClosesRejectedRequestBody(t *testing.T) {
	for _, tc := range []struct{ target, allow string }{
		{"file:///private", ""},
		{"http://user:secret@app.example", ""},
		{"http://app.example", "*"},
	} {
		t.Run(tc.target+tc.allow, func(t *testing.T) {
			t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", tc.allow)
			body := &trackedRequestBody{}
			req, err := http.NewRequest(http.MethodPost, tc.target, body)
			if err != nil {
				t.Fatal(err)
			}
			_, err = NewClient(time.Second).Do(req)
			if err == nil || !body.closed {
				t.Fatalf("rejected request body must be closed: err=%v closed=%v", err, body.closed)
			}
		})
	}
}

func TestClientIgnoresInheritedProxy(t *testing.T) {
	var proxyCalls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { proxyCalls.Add(1); w.WriteHeader(200) }))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", "")
	_, err := NewClient(time.Second).Get("http://10.1.2.3")
	if err == nil || proxyCalls.Load() != 0 {
		t.Fatalf("inherited proxy bypass: err=%v proxy calls=%d", err, proxyCalls.Load())
	}
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var reached atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1) }))
			defer target.Close()
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, status) }))
			defer source.Close()
			t.Setenv("APP_ALLOWED_PRIVATE_HOSTS", strings.TrimPrefix(source.URL, "http://")+","+strings.TrimPrefix(target.URL, "http://"))
			resp, err := NewClient(time.Second).Post(source.URL, "application/json", strings.NewReader(`{"app_token":"sensitive","webhook_secret":"secret"}`))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != status || reached.Load() != 0 {
				t.Fatalf("redirect followed: status=%d target requests=%d", resp.StatusCode, reached.Load())
			}
		})
	}
}
