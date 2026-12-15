package webhooks

import (
	"context"
	"errors"
	"net"
	"net/http"
)

const (
	// ReadyPath is the gateway readiness path.
	ReadyPath = "/readyz"
	// ReadyPort is the plain HTTP port the gateway serves readiness on.
	ReadyPort int32 = 8081
)

// ReadyHandler serves the gateway readiness endpoint.
type ReadyHandler struct {
	ready func() bool
}

// NewReadyHandler returns a handler that reports ready when ready returns true.
func NewReadyHandler(ready func() bool) *ReadyHandler {
	return &ReadyHandler{ready: ready}
}

func (h *ReadyHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	if request.URL.Path != ReadyPath {
		http.NotFound(response, request)
		return
	}
	if request.Method != http.MethodGet {
		response.Header().Set("Allow", http.MethodGet)
		response.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if h.ready == nil || !h.ready() {
		response.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	response.WriteHeader(http.StatusOK)
}

// ServeReady serves the readiness endpoint over plain HTTP until the context
// ends or the server fails.
func ServeReady(ctx context.Context, listener net.Listener, ready func() bool) error {
	if listener == nil {
		return errors.New("gateway readiness: listener is nil")
	}

	server := &http.Server{
		Handler:           NewReadyHandler(ready),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	served := make(chan error, 1)
	go func() {
		served <- server.Serve(listener)
	}()

	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		err := server.Shutdown(shutdown)
		cancel()
		return err
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
