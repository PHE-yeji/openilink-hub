package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

type readinessKey struct{}

type readiness struct {
	once  sync.Once
	ready chan struct{}
}

type observedListener struct {
	net.Listener
	onClose func(net.Conn)
}

func (listener observedListener) Accept() (net.Conn, error) {
	conn, err := listener.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &observedConn{Conn: conn, onClose: listener.onClose}, nil
}

type observedConn struct {
	net.Conn
	onClose func(net.Conn)
}

func (conn *observedConn) Close() error {
	err := conn.Conn.Close()
	conn.onClose(conn)
	return err
}

// NotifyReady reports that initialization and listener binding succeeded. It is
// harmless for console contexts, and safe to call more than once.
func NotifyReady(ctx context.Context) {
	if r, ok := ctx.Value(readinessKey{}).(*readiness); ok {
		r.once.Do(func() { close(r.ready) })
	}
}

// Serve does not return until HTTP shutdown completes, including active
// requests. The caller owns application workers and database cleanup.
func Serve(ctx context.Context, server *http.Server, listener net.Listener) error {
	// net/http does not drain hijacked (WebSocket) connections. Track those
	// connections and join handlers too, so no handler uses a closing database.
	var mu sync.Mutex
	var handlers sync.WaitGroup
	closing := false
	hijacked := make(map[net.Conn]struct{})
	// Hijacked connections never receive StateClosed from net/http. Observe
	// Close directly to avoid retaining every past WebSocket for server lifetime.
	listener = observedListener{Listener: listener, onClose: func(conn net.Conn) {
		mu.Lock()
		delete(hijacked, conn)
		mu.Unlock()
	}}
	previousState := server.ConnState
	server.ConnState = func(conn net.Conn, state http.ConnState) {
		mu.Lock()
		closeNow := false
		switch state {
		case http.StateHijacked:
			if closing {
				closeNow = true
			} else {
				hijacked[conn] = struct{}{}
			}
		case http.StateClosed:
			delete(hijacked, conn)
		}
		mu.Unlock()
		if closeNow {
			conn.Close()
		}
		if previousState != nil {
			previousState(conn, state)
		}
	}
	handler := server.Handler
	if handler == nil {
		handler = http.DefaultServeMux
	}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		mu.Lock()
		if closing {
			mu.Unlock()
			http.Error(w, "server shutting down", http.StatusServiceUnavailable)
			return
		}
		handlers.Add(1)
		mu.Unlock()
		defer handlers.Done()
		handler.ServeHTTP(w, request)
	})
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	NotifyReady(ctx)
	var serveErr error
	serveReturned := false
	select {
	case serveErr = <-done:
		serveReturned = true
	case <-ctx.Done():
	}
	mu.Lock()
	closing = true
	connections := make([]net.Conn, 0, len(hijacked))
	for conn := range hijacked {
		connections = append(connections, conn)
	}
	mu.Unlock()
	for _, conn := range connections {
		conn.Close()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	shutdownErr := server.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		shutdownErr = errors.Join(fmt.Errorf("HTTP shutdown: %w", shutdownErr), server.Close())
	}
	if !serveReturned {
		serveErr = <-done
	}
	handlers.Wait()
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(serveErr, shutdownErr)
}
