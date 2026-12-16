package webhooks

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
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
	Routes  []Route
	Secrets map[string]string
}

const defaultPayloadLimit int64 = 1 << 20

// Handler serves GitHub webhook requests.
type Handler struct {
	Logger       *log.Logger
	snapshot     atomic.Pointer[Snapshot]
	publisher    MessagePublisher
	payloadLimit int64
	ready        func() bool
	mu           sync.Mutex
	pending      map[string]map[string]struct{}
}

// NewHandler returns a handler that serves the snapshot. A ready function
// reports whether the handler can publish. A nil function always allows it.
func NewHandler(
	snapshot *Snapshot,
	publisher MessagePublisher,
	payloadLimit int64,
	ready ...func() bool,
) *Handler {
	if payloadLimit <= 0 {
		payloadLimit = defaultPayloadLimit
	}
	handler := &Handler{
		publisher:    publisher,
		payloadLimit: payloadLimit,
	}
	if len(ready) > 0 {
		handler.ready = ready[0]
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

	repo, snapshot, err := h.matchRepo(body)
	if err != nil {
		h.logf("gateway: match webhook repository: %v", err)
		response.WriteHeader(http.StatusBadRequest)
		return
	}
	if repo == nil {
		response.WriteHeader(http.StatusAccepted)
		return
	}

	secret, ok := snapshot.Secrets[repo.Secret]
	if !ok || !verifySignature(secret, body, request.Header.Get("X-Hub-Signature-256")) {
		response.WriteHeader(http.StatusUnauthorized)
		return
	}

	route := findRoute(snapshot.Routes, repo.URI)
	if route == nil {
		response.WriteHeader(http.StatusAccepted)
		return
	}

	event := strings.ToLower(request.Header.Get("X-GitHub-Event"))
	if event == "" || validateEvent(event) != nil {
		response.WriteHeader(http.StatusAccepted)
		return
	}

	subjects := matchingSubjects(route.Webhooks, event, body)
	if len(subjects) == 0 {
		response.WriteHeader(http.StatusAccepted)
		return
	}

	if !h.canPublish() {
		response.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	if err := h.publish(request.Context(), subjects, body, request.Header); err != nil {
		response.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	response.WriteHeader(http.StatusAccepted)
}

func findRoute(routes []Route, uri string) *Route {
	for index := range routes {
		normalized, err := normalizeURI(routes[index].URI)
		if err != nil || normalized != uri {
			continue
		}
		return &routes[index]
	}
	return nil
}

func matchingSubjects(webhooks []RouteWebhook, event string, body []byte) []string {
	var subjects []string
	for _, webhook := range webhooks {
		if !matchesEvent(webhook.Events, event) {
			continue
		}
		if !matchesFilters(webhook.Filters, body) {
			continue
		}
		subjects = append(subjects, webhook.Subject)
	}
	return subjects
}

func matchesEvent(events []string, event string) bool {
	if len(events) == 0 {
		return true
	}
	for _, configured := range events {
		if strings.EqualFold(configured, event) {
			return true
		}
	}
	return false
}

func (h *Handler) readBody(response http.ResponseWriter, request *http.Request) ([]byte, bool) {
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
			h.logf("gateway: read webhook body: %v", err)
			response.WriteHeader(http.StatusInternalServerError)
		}
		return nil, false
	}
	return body, true
}

func (h *Handler) matchRepo(body []byte) (*Repo, *Snapshot, error) {
	snapshot := h.snapshot.Load()
	if snapshot == nil || snapshot.Config == nil {
		return nil, snapshot, nil
	}

	var payload struct {
		Repository struct {
			HTMLURL string `json:"html_url"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, snapshot, fmt.Errorf("parse payload: %w", err)
	}

	uri, err := normalizeURI(payload.Repository.HTMLURL)
	if err != nil {
		return nil, snapshot, fmt.Errorf("normalize repository URI: %w", err)
	}

	for index := range snapshot.Config.Repos {
		if snapshot.Config.Repos[index].URI == uri {
			return &snapshot.Config.Repos[index], snapshot, nil
		}
	}
	return nil, snapshot, nil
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

func (h *Handler) canPublish() bool {
	return h.ready == nil || h.ready()
}

func (h *Handler) logf(format string, values ...any) {
	logger := h.Logger
	if logger == nil {
		logger = log.Default()
	}
	logger.Printf(format, values...)
}

func (h *Handler) publish(
	ctx context.Context,
	subjects []string,
	body []byte,
	requestHeader http.Header,
) error {
	if h.publisher == nil {
		return errors.New("publish webhook: publisher is nil")
	}

	headers := forwardHeaders(requestHeader)
	delivery := requestHeader.Get("X-GitHub-Delivery")
	stored := h.pendingFor(delivery)
	var failures []error
	for _, subject := range subjects {
		messageHeaders := cloneHeader(headers)
		messageID := ""
		if delivery != "" {
			messageID = webhookMessageID(delivery, subject)
			if _, ok := stored[messageID]; ok {
				continue
			}
			messageHeaders.Set(nats.MsgIdHdr, messageID)
		}
		message := &nats.Msg{
			Subject: subject,
			Header:  messageHeaders,
			Data:    body,
		}
		ack, err := h.publisher.PublishMsg(message, nats.Context(ctx))
		if err != nil {
			failures = append(failures, fmt.Errorf("publish webhook to %q: %w", subject, err))
			continue
		}
		if ack == nil {
			failures = append(failures, fmt.Errorf("publish webhook to %q: no acknowledgement", subject))
			continue
		}
		if delivery != "" {
			stored[messageID] = struct{}{}
		}
	}
	h.recordPending(delivery, stored, len(failures) == 0)
	return errors.Join(failures...)
}

func (h *Handler) pendingFor(delivery string) map[string]struct{} {
	if delivery == "" {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	stored := make(map[string]struct{}, len(h.pending[delivery]))
	for messageID := range h.pending[delivery] {
		stored[messageID] = struct{}{}
	}
	return stored
}

func (h *Handler) recordPending(delivery string, stored map[string]struct{}, complete bool) {
	if delivery == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if complete {
		delete(h.pending, delivery)
		return
	}
	if h.pending == nil {
		h.pending = make(map[string]map[string]struct{})
	}
	h.pending[delivery] = stored
}

const webhookMessageKind = "webhook"

func webhookMessageID(delivery, subject string) string {
	value := strings.Join([]string{webhookMessageKind, delivery, subject}, "\x00")
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

var forwardedHeaders = []string{
	"X-GitHub-Event",
	"X-GitHub-Delivery",
	"X-GitHub-Hook-ID",
	"X-GitHub-Hook-Installation-Target-ID",
	"X-GitHub-Hook-Installation-Target-Type",
	"Content-Type",
	"User-Agent",
}

func forwardHeaders(source http.Header) nats.Header {
	headers := make(nats.Header, len(forwardedHeaders))
	for _, key := range forwardedHeaders {
		values := source.Values(key)
		if len(values) == 0 {
			continue
		}
		headers[key] = append([]string(nil), values...)
	}
	return headers
}

func cloneHeader(source nats.Header) nats.Header {
	headers := make(nats.Header, len(source))
	for key, values := range source {
		headers[key] = append([]string(nil), values...)
	}
	return headers
}
