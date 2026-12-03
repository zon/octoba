package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/nats-io/nats.go"
)

// MessagePublisher publishes a message and waits for the stream to store it.
type MessagePublisher interface {
	PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error)
}

// Snapshot is the gateway configuration used to handle one request.
type Snapshot struct {
	Config  *Config
	Secrets map[string]string
}

// Handler serves GitHub webhook requests.
type Handler struct {
	snapshot     atomic.Pointer[Snapshot]
	publisher    MessagePublisher
	payloadLimit int64
}

// NewHandler returns a handler that serves the snapshot.
func NewHandler(snapshot *Snapshot, publisher MessagePublisher, payloadLimit int64) *Handler {
	handler := &Handler{
		publisher:    publisher,
		payloadLimit: payloadLimit,
	}
	handler.snapshot.Store(snapshot)
	return handler
}

// SetSnapshot replaces the config snapshot used for later requests.
func (h *Handler) SetSnapshot(snapshot *Snapshot) {
	h.snapshot.Store(snapshot)
}

// Reload reads the config and repo secrets and replaces the snapshot.
func (h *Handler) Reload(configPath, secretDir string) error {
	snapshot, err := LoadSnapshot(configPath, secretDir)
	if err != nil {
		return err
	}
	h.SetSnapshot(snapshot)
	return nil
}

func (h *Handler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		response.Header().Set("Allow", http.MethodPost)
		response.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	body, ok := h.readBody(response, request)
	if !ok {
		return
	}

	repo, snapshot := h.matchRepo(body)
	if repo == nil {
		response.WriteHeader(http.StatusAccepted)
		return
	}

	secret, ok := snapshot.Secrets[repo.Secret]
	if !ok || !verifySignature(secret, body, request.Header.Get("X-Hub-Signature-256")) {
		response.WriteHeader(http.StatusUnauthorized)
		return
	}

	event := strings.ToLower(request.Header.Get("X-GitHub-Event"))
	if event == "" {
		response.WriteHeader(http.StatusAccepted)
		return
	}

	if err := h.publish(repo, event, body); err != nil {
		response.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	response.WriteHeader(http.StatusAccepted)
}

func (h *Handler) readBody(response http.ResponseWriter, request *http.Request) ([]byte, bool) {
	if h.payloadLimit <= 0 {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			response.WriteHeader(http.StatusAccepted)
			return nil, false
		}
		return body, true
	}

	if request.ContentLength > h.payloadLimit {
		response.WriteHeader(http.StatusRequestEntityTooLarge)
		return nil, false
	}

	body, err := io.ReadAll(http.MaxBytesReader(response, request.Body, h.payloadLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			response.WriteHeader(http.StatusRequestEntityTooLarge)
		} else {
			response.WriteHeader(http.StatusAccepted)
		}
		return nil, false
	}
	return body, true
}

func (h *Handler) matchRepo(body []byte) (*Repo, *Snapshot) {
	snapshot := h.snapshot.Load()
	if snapshot == nil || snapshot.Config == nil {
		return nil, snapshot
	}

	var payload struct {
		Repository struct {
			HTMLURL string `json:"html_url"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, snapshot
	}

	uri, err := normalizeURI(payload.Repository.HTMLURL)
	if err != nil {
		return nil, snapshot
	}

	for index := range snapshot.Config.Repos {
		if snapshot.Config.Repos[index].URI == uri {
			return &snapshot.Config.Repos[index], snapshot
		}
	}
	return nil, snapshot
}

func verifySignature(secret string, body []byte, header string) bool {
	const prefix = "sha256="
	if !strings.HasPrefix(header, prefix) {
		return false
	}

	signature, err := hex.DecodeString(strings.TrimPrefix(header, prefix))
	if err != nil {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(signature, mac.Sum(nil))
}

func (h *Handler) publish(repo *Repo, event string, body []byte) error {
	if h.publisher == nil {
		return errors.New("publish webhook: publisher is nil")
	}

	_, path, _ := strings.Cut(repo.URI, "/")
	message := &nats.Msg{
		Subject: "github." + path + "." + event,
		Data:    body,
	}
	_, err := h.publisher.PublishMsg(message)
	return err
}
