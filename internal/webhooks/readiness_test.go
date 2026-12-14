package webhooks

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadyHandler(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		ready  func() bool
		want   int
	}{
		{
			name:   "ready",
			method: http.MethodGet,
			path:   ReadyPath,
			ready:  func() bool { return true },
			want:   http.StatusOK,
		},
		{
			name:   "not ready",
			method: http.MethodGet,
			path:   ReadyPath,
			ready:  func() bool { return false },
			want:   http.StatusServiceUnavailable,
		},
		{
			name:   "unknown",
			method: http.MethodGet,
			path:   ReadyPath,
			ready:  nil,
			want:   http.StatusServiceUnavailable,
		},
		{
			name:   "other path",
			method: http.MethodGet,
			path:   "/healthz",
			ready:  func() bool { return true },
			want:   http.StatusNotFound,
		},
		{
			name:   "other method",
			method: http.MethodPost,
			path:   ReadyPath,
			ready:  func() bool { return true },
			want:   http.StatusMethodNotAllowed,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, nil)
			response := httptest.NewRecorder()

			NewReadyHandler(test.ready).ServeHTTP(response, request)

			if response.Code != test.want {
				t.Errorf("status = %d, want %d", response.Code, test.want)
			}
		})
	}
}

func TestServeReadyTracksConnectionState(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	var ready atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- ServeReady(ctx, listener, ready.Load)
	}()

	url := "http://" + listener.Addr().String() + ReadyPath
	waitForReadyStatus(t, url, http.StatusServiceUnavailable)

	ready.Store(true)
	waitForReadyStatus(t, url, http.StatusOK)

	ready.Store(false)
	waitForReadyStatus(t, url, http.StatusServiceUnavailable)

	ready.Store(true)
	waitForReadyStatus(t, url, http.StatusOK)

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeReady() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeReady() did not stop")
	}
}

func waitForReadyStatus(t *testing.T, url string, want int) {
	t.Helper()

	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(5 * time.Second)
	for {
		response, err := client.Get(url)
		if err == nil {
			response.Body.Close()
			if response.StatusCode == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s status did not become %d", url, want)
		}
		time.Sleep(time.Millisecond)
	}
}
