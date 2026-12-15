//go:build seam

package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nats-io/nats.go"
)

const testSecret = "test-secret"

func TestHandlerRejectsNonPOST(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			handler := newTestHandler(publisher)

			response := serve(handler, method, `{"repository":{"html_url":"https://github.com/zon/octoba"}}`, "")

			if response.Code != http.StatusMethodNotAllowed {
				t.Errorf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
			}
			if response.Header().Get("Allow") != http.MethodPost {
				t.Errorf("Allow = %q, want %q", response.Header().Get("Allow"), http.MethodPost)
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
		})
	}
}

func TestHandlerRejectsOversizedBody(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		contentLength int64
	}{
		{
			name:          "known length",
			body:          `{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
			contentLength: int64(len(`{"repository":{"html_url":"https://github.com/zon/octoba"}}`)),
		},
		{
			name:          "unknown length",
			body:          `{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
			contentLength: -1,
		},
		{
			name:          "rejected before parsing",
			body:          `{"repository":`,
			contentLength: -1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			handler := NewHandler(testSnapshot(), publisher, int64(len(tt.body)-1))

			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body))
			request.ContentLength = tt.contentLength
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("status = %d, want %d", response.Code, http.StatusRequestEntityTooLarge)
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
		})
	}
}

func TestHandlerAcceptsBodyAtPayloadLimit(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	publisher := &fakeHandlerPublisher{}
	handler := NewHandler(testSnapshot(), publisher, int64(len(body)))

	response := serve(handler, http.MethodPost, body, "push")

	if response.Code != http.StatusAccepted {
		t.Errorf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 1 {
		t.Errorf("publish calls = %d, want one", publisher.publishes)
	}
}

func TestHandlerRejectsOversizedBodyWithNonPositiveLimit(t *testing.T) {
	body := strings.Repeat("a", int(defaultPayloadLimit)+1)
	tests := []struct {
		name          string
		payloadLimit  int64
		contentLength int64
	}{
		{name: "zero limit with known length", payloadLimit: 0, contentLength: int64(len(body))},
		{name: "zero limit with unknown length", payloadLimit: 0, contentLength: -1},
		{name: "negative limit with known length", payloadLimit: -1, contentLength: int64(len(body))},
		{name: "negative limit with unknown length", payloadLimit: -1, contentLength: -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			handler := NewHandler(testSnapshot(), publisher, tt.payloadLimit)
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			request.ContentLength = tt.contentLength
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("status = %d, want %d", response.Code, http.StatusRequestEntityTooLarge)
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
		})
	}
}

func TestHandlerMatchesNormalizedRepo(t *testing.T) {
	tests := []struct {
		name        string
		htmlURL     string
		wantSubject string
	}{
		{name: "scheme", htmlURL: "https://github.com/zon/octoba", wantSubject: "github.zon/octoba.push"},
		{name: "mixed case", htmlURL: "HTTPS://GitHub.com/Zon/Octoba", wantSubject: "github.zon/octoba.push"},
		{name: "trailing slash and git suffix", htmlURL: "https://github.com/zon/octoba.git/", wantSubject: "github.zon/octoba.push"},
		{name: "nested path", htmlURL: "https://gitlab.com/group/subgroup/project.git", wantSubject: "github.group/subgroup/project.push"},
		{name: "dotted path", htmlURL: "https://github.com/zon/v1.0", wantSubject: "github.zon/v1%2E0.push"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			handler := newTestHandler(publisher)
			body := `{"repository":{"html_url":"` + tt.htmlURL + `"}}`

			response := serve(handler, http.MethodPost, body, "Push")

			if response.Code != http.StatusAccepted {
				t.Errorf("status = %d, want %d", response.Code, http.StatusAccepted)
			}
			if publisher.publishes != 1 {
				t.Fatalf("publish calls = %d, want one", publisher.publishes)
			}
			message := publisher.messages[0]
			if string(message.Data) != body {
				t.Errorf("published data = %q, want %q", message.Data, body)
			}
			if message.Subject != tt.wantSubject {
				t.Errorf("subject = %q, want %q", message.Subject, tt.wantSubject)
			}
		})
	}
}

func TestHandlerIgnoresUnknownRepo(t *testing.T) {
	publisher := &fakeHandlerPublisher{}
	handler := newTestHandler(publisher)

	response := serve(handler, http.MethodPost, `{"repository":{"html_url":"https://github.com/zon/other"}}`, "push")

	if response.Code != http.StatusAccepted {
		t.Errorf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}
}

func TestHandlerRejectsInvalidJSON(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "truncated", body: `{"repository":`},
		{name: "empty body", body: ``},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			logs := &handlerLogRecorder{}
			handler := newTestHandler(publisher)
			handler.Logger = log.New(logs, "", 0)

			response := serve(handler, http.MethodPost, tt.body, "push")

			if response.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", response.Code, http.StatusBadRequest)
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
			if !strings.Contains(logs.String(), "parse payload") {
				t.Errorf("logs = %q, want a parse failure", logs.String())
			}
		})
	}
}

func TestHandlerRejectsInvalidRepositoryURI(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "missing repository", body: `{}`},
		{name: "empty repository", body: `{"repository":{}}`},
		{name: "null repository", body: `{"repository":null}`},
		{name: "missing path", body: `{"repository":{"html_url":"https://github.com"}}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			logs := &handlerLogRecorder{}
			handler := newTestHandler(publisher)
			handler.Logger = log.New(logs, "", 0)

			response := serve(handler, http.MethodPost, tt.body, "push")

			if response.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", response.Code, http.StatusBadRequest)
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
			if !strings.Contains(logs.String(), "normalize repository URI") {
				t.Errorf("logs = %q, want a normalize failure", logs.String())
			}
		})
	}
}

func TestHandlerReturnsInternalServerErrorWhenBodyReadFails(t *testing.T) {
	tests := []struct {
		name         string
		payloadLimit int64
	}{
		{name: "default limit", payloadLimit: 0},
		{name: "negative limit", payloadLimit: -1},
		{name: "with limit", payloadLimit: 1024},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			logs := &handlerLogRecorder{}
			handler := NewHandler(testSnapshot(), publisher, tt.payloadLimit)
			handler.Logger = log.New(logs, "", 0)
			request := httptest.NewRequest(http.MethodPost, "/", failingBodyReader{})
			request.Header.Set("X-GitHub-Event", "push")
			request.Header.Set("X-Hub-Signature-256", sign(testSecret, ""))
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want %d", response.Code, http.StatusInternalServerError)
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
			if !strings.Contains(logs.String(), "read webhook body") {
				t.Errorf("logs = %q, want a read failure", logs.String())
			}
		})
	}
}

func TestHandlerReturnsServiceUnavailableWhenPublishFails(t *testing.T) {
	publisher := &fakeHandlerPublisher{err: errors.New("publish failed")}
	handler := newTestHandler(publisher)

	response := serve(
		handler,
		http.MethodPost,
		`{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
		"push",
	)

	if response.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}

func TestHandlerReturnsServiceUnavailableWhenNotReady(t *testing.T) {
	publisher := &fakeHandlerPublisher{}
	handler := NewHandler(testSnapshot(), publisher, 0, func() bool { return false })

	response := serve(
		handler,
		http.MethodPost,
		`{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
		"push",
	)

	if response.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}
}

func TestHandlerAcceptsFilteredOrIgnoredRequestWhenNotReady(t *testing.T) {
	rejectBot := Filters{
		Reject: []Filter{{Path: "sender.login", Values: []string{"dependabot[bot]"}}},
	}
	tests := []struct {
		name     string
		snapshot *Snapshot
		body     string
		event    string
	}{
		{
			name:     "unknown repo",
			snapshot: testSnapshot(),
			body:     `{"repository":{"html_url":"https://github.com/zon/other"}}`,
			event:    "push",
		},
		{
			name:     "missing event",
			snapshot: testSnapshot(),
			body:     `{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
			event:    "",
		},
		{
			name:     "filtered event",
			snapshot: testSnapshot(),
			body:     `{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
			event:    "issues",
		},
		{
			name:     "rejected filter",
			snapshot: filterSnapshot(rejectBot),
			body:     `{"repository":{"html_url":"https://github.com/zon/octoba"},"sender":{"login":"dependabot[bot]"}}`,
			event:    "push",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			handler := NewHandler(tt.snapshot, publisher, 0, func() bool { return false })

			response := serve(handler, http.MethodPost, tt.body, tt.event)

			if response.Code != http.StatusAccepted {
				t.Errorf("status = %d, want %d", response.Code, http.StatusAccepted)
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
		})
	}
}

func TestHandlerPublishesWhenReady(t *testing.T) {
	publisher := &fakeHandlerPublisher{}
	ready := false
	handler := NewHandler(testSnapshot(), publisher, 0, func() bool { return ready })

	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	if response := serve(handler, http.MethodPost, body, "push"); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status while not ready = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}

	ready = true
	if response := serve(handler, http.MethodPost, body, "push"); response.Code != http.StatusAccepted {
		t.Errorf("status when ready = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 1 {
		t.Errorf("publish calls = %d, want one", publisher.publishes)
	}
}

func TestHandlerFiltersEvents(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	openBody := `{"repository":{"html_url":"https://gitlab.com/group/subgroup/project"}}`

	tests := []struct {
		name          string
		body          string
		event         string
		wantPublishes int
		wantSubject   string
	}{
		{
			name:          "configured event",
			body:          body,
			event:         "push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:          "configured event ignores case",
			body:          body,
			event:         "Push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:          "empty list matches every event",
			body:          openBody,
			event:         "issues",
			wantPublishes: 1,
			wantSubject:   "github.group/subgroup/project.issues",
		},
		{
			name:          "filtered event",
			body:          body,
			event:         "issues",
			wantPublishes: 0,
		},
		{
			name:          "missing event header",
			body:          body,
			event:         "",
			wantPublishes: 0,
		},
		{
			name:          "event with dot",
			body:          openBody,
			event:         "issues.opened",
			wantPublishes: 0,
		},
		{
			name:          "event with star",
			body:          openBody,
			event:         "issues.*",
			wantPublishes: 0,
		},
		{
			name:          "event with greater than",
			body:          openBody,
			event:         "issues.>",
			wantPublishes: 0,
		},
		{
			name:          "event with whitespace",
			body:          openBody,
			event:         "issues opened",
			wantPublishes: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			handler := newTestHandler(publisher)

			response := serve(handler, http.MethodPost, tt.body, tt.event)

			if response.Code != http.StatusAccepted {
				t.Errorf("status = %d, want %d", response.Code, http.StatusAccepted)
			}
			if publisher.publishes != tt.wantPublishes {
				t.Fatalf("publish calls = %d, want %d", publisher.publishes, tt.wantPublishes)
			}
			if tt.wantSubject != "" {
				if got := publisher.messages[0].Subject; got != tt.wantSubject {
					t.Errorf("subject = %q, want %q", got, tt.wantSubject)
				}
			}
		})
	}
}

func TestHandlerAppliesRepoFilters(t *testing.T) {
	bodyWith := func(properties string) string {
		body := `{"repository":{"html_url":"https://github.com/zon/octoba"}`
		if properties != "" {
			body += "," + properties
		}
		return body + "}"
	}

	requireRef := Filters{
		Require: []Filter{{Path: "ref", Values: []string{"refs/heads/main"}}},
	}
	rejectBot := Filters{
		Reject: []Filter{{Path: "sender.login", Values: []string{"dependabot[bot]"}}},
	}
	requireDraftFalse := Filters{
		Require: []Filter{{Path: "draft", Values: []string{"false"}}},
	}
	rejectDraftTrue := Filters{
		Reject: []Filter{{Path: "draft", Values: []string{"true"}}},
	}
	requireRefAndAction := Filters{
		Require: []Filter{
			{Path: "ref", Values: []string{"refs/heads/main"}},
			{Path: "action", Values: []string{"opened"}},
		},
	}

	tests := []struct {
		name          string
		filters       Filters
		body          string
		event         string
		wantPublishes int
		wantSubject   string
	}{
		{
			name:          "matching require",
			filters:       requireRef,
			body:          bodyWith(`"ref":"refs/heads/main"`),
			event:         "push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:    "non-matching require",
			filters: requireRef,
			body:    bodyWith(`"ref":"refs/heads/other"`),
			event:   "push",
		},
		{
			name:    "matching reject",
			filters: rejectBot,
			body:    bodyWith(`"sender":{"login":"dependabot[bot]"}`),
			event:   "push",
		},
		{
			name:          "non-matching reject",
			filters:       rejectBot,
			body:          bodyWith(`"sender":{"login":"zon"}`),
			event:         "push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:    "missing require property",
			filters: requireDraftFalse,
			body:    bodyWith(""),
			event:   "push",
		},
		{
			name:    "non-string require property",
			filters: requireDraftFalse,
			body:    bodyWith(`"draft":false`),
			event:   "push",
		},
		{
			name:          "missing reject property",
			filters:       rejectDraftTrue,
			body:          bodyWith(""),
			event:         "push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:          "non-string reject property",
			filters:       rejectDraftTrue,
			body:          bodyWith(`"draft":true`),
			event:         "push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:          "every require matches",
			filters:       requireRefAndAction,
			body:          bodyWith(`"ref":"refs/heads/main","action":"opened"`),
			event:         "push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:    "one require fails",
			filters: requireRefAndAction,
			body:    bodyWith(`"ref":"refs/heads/main","action":"closed"`),
			event:   "push",
		},
		{
			name:    "case-sensitive require",
			filters: requireRef,
			body:    bodyWith(`"ref":"refs/heads/Main"`),
			event:   "push",
		},
		{
			name:          "empty filters",
			filters:       Filters{},
			body:          bodyWith(`"ref":"refs/heads/other"`),
			event:         "push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:          "empty lists",
			filters:       Filters{Require: []Filter{}, Reject: []Filter{}},
			body:          bodyWith(`"ref":"refs/heads/other"`),
			event:         "push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:          "matching require on issues event",
			filters:       requireRef,
			body:          bodyWith(`"ref":"refs/heads/main","action":"opened"`),
			event:         "issues",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.issues",
		},
		{
			name:    "failing reject on issues event",
			filters: rejectBot,
			body:    bodyWith(`"sender":{"login":"dependabot[bot]"}`),
			event:   "issues",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			handler := NewHandler(filterSnapshot(tt.filters), publisher, 0)

			response := serve(handler, http.MethodPost, tt.body, tt.event)

			if response.Code != http.StatusAccepted {
				t.Errorf("status = %d, want %d", response.Code, http.StatusAccepted)
			}
			if publisher.publishes != tt.wantPublishes {
				t.Fatalf("publish calls = %d, want %d", publisher.publishes, tt.wantPublishes)
			}
			if tt.wantSubject != "" {
				if got := publisher.messages[0].Subject; got != tt.wantSubject {
					t.Errorf("subject = %q, want %q", got, tt.wantSubject)
				}
			}
		})
	}
}

func TestHandlerRejectsInvalidPublishSubject(t *testing.T) {
	tests := []struct {
		name  string
		repo  *Repo
		event string
	}{
		{
			name:  "repo URI without path",
			repo:  &Repo{URI: "github.com"},
			event: "push",
		},
		{
			name:  "event with dot",
			repo:  &Repo{URI: "github.com/zon/octoba"},
			event: "issues.opened",
		},
		{
			name:  "event with wildcard",
			repo:  &Repo{URI: "github.com/zon/octoba"},
			event: "issues.*",
		},
		{
			name:  "event with whitespace",
			repo:  &Repo{URI: "github.com/zon/octoba"},
			event: "issues opened",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			handler := newTestHandler(publisher)

			err := handler.publish(tt.repo, tt.event, []byte(`{}`), http.Header{})
			if err == nil {
				t.Fatal("publish() error = nil, want error")
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
		})
	}
}

func TestHandlerCopiesAllowedHeadersAndDropsOthers(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	forwarded := map[string]string{
		"X-GitHub-Event":                         "push",
		"X-GitHub-Delivery":                      "delivery-1",
		"X-GitHub-Hook-ID":                       "hook-1",
		"X-GitHub-Hook-Installation-Target-ID":   "installation-1",
		"X-GitHub-Hook-Installation-Target-Type": "repository",
		"Content-Type":                           "application/json",
		"User-Agent":                             "GitHub-Hookshot/test",
	}

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.Header.Set("X-Hub-Signature-256", sign(testSecret, body))
	for key, value := range forwarded {
		request.Header.Set(key, value)
	}
	request.Header.Set("X-Other", "drop")
	request.Header.Set("Authorization", "drop")

	publisher := &fakeHandlerPublisher{}
	response := httptest.NewRecorder()
	newTestHandler(publisher).ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 1 {
		t.Fatalf("publish calls = %d, want one", publisher.publishes)
	}

	message := publisher.messages[0]
	for key, value := range forwarded {
		if got := message.Header.Get(key); got != value {
			t.Errorf("header %q = %q, want %q", key, got, value)
		}
	}
	for _, key := range []string{"X-Other", "Authorization", "X-Hub-Signature-256"} {
		if values := message.Header.Values(key); len(values) != 0 {
			t.Errorf("header %q = %v, want it dropped", key, values)
		}
	}
}

func TestHandlerSetsMessageIDFromDelivery(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.Header.Set("X-Hub-Signature-256", sign(testSecret, body))
	request.Header.Set("X-GitHub-Event", "push")
	request.Header.Set("X-GitHub-Delivery", "delivery-1")

	publisher := &fakeHandlerPublisher{}
	response := httptest.NewRecorder()
	newTestHandler(publisher).ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 1 {
		t.Fatalf("publish calls = %d, want one", publisher.publishes)
	}

	message := publisher.messages[0]
	if got := message.Header.Get(nats.MsgIdHdr); got != "delivery-1" {
		t.Errorf("%s = %q, want %q", nats.MsgIdHdr, got, "delivery-1")
	}
}

func TestHandlerOmitsMessageIDWithoutDelivery(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	publisher := &fakeHandlerPublisher{}
	handler := newTestHandler(publisher)

	response := serve(handler, http.MethodPost, body, "push")

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 1 {
		t.Fatalf("publish calls = %d, want one", publisher.publishes)
	}
	if values := publisher.messages[0].Header.Values(nats.MsgIdHdr); len(values) != 0 {
		t.Errorf("%s = %v, want it absent", nats.MsgIdHdr, values)
	}
}

func TestHandlerReturnsServiceUnavailableWithoutAcknowledgement(t *testing.T) {
	publisher := &fakeHandlerPublisher{skipAck: true}
	handler := newTestHandler(publisher)

	response := serve(
		handler,
		http.MethodPost,
		`{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
		"push",
	)

	if response.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}

func TestHandlerVerifiesSignature(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`

	tests := []struct {
		name       string
		signature  string
		wantStatus int
		wantCount  int
	}{
		{
			name:       "valid",
			signature:  sign(testSecret, body),
			wantStatus: http.StatusAccepted,
			wantCount:  1,
		},
		{
			name:       "wrong body",
			signature:  sign(testSecret, `{"repository":{"html_url":"https://github.com/zon/other"}}`),
			wantStatus: http.StatusUnauthorized,
			wantCount:  0,
		},
		{
			name:       "wrong secret",
			signature:  sign("wrong-secret", body),
			wantStatus: http.StatusUnauthorized,
			wantCount:  0,
		},
		{
			name:       "missing header",
			signature:  "",
			wantStatus: http.StatusUnauthorized,
			wantCount:  0,
		},
		{
			name:       "missing prefix",
			signature:  strings.TrimPrefix(sign(testSecret, body), "sha256="),
			wantStatus: http.StatusUnauthorized,
			wantCount:  0,
		},
		{
			name:       "invalid hex",
			signature:  "sha256=not-hex",
			wantStatus: http.StatusUnauthorized,
			wantCount:  0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakeHandlerPublisher{}
			handler := newTestHandler(publisher)

			response := serveWithSignature(handler, http.MethodPost, body, "push", tt.signature)

			if response.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", response.Code, tt.wantStatus)
			}
			if publisher.publishes != tt.wantCount {
				t.Errorf("publish calls = %d, want %d", publisher.publishes, tt.wantCount)
			}
		})
	}
}

func TestHandlerReloadAcceptsNewSecret(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "webhooks.yaml")
	secretsDir := filepath.Join(dir, "repos")

	config := `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
    events: [push]
`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	writeRepoSecret(t, secretsDir, "octoba-webhooks", "old-secret")

	snapshot, err := LoadSnapshot(configPath, secretsDir)
	if err != nil {
		t.Fatalf("LoadSnapshot() error = %v", err)
	}

	publisher := &fakeHandlerPublisher{}
	handler := NewHandler(snapshot, publisher, 0)
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`

	response := serveWithSignature(handler, http.MethodPost, body, "push", sign("old-secret", body))
	if response.Code != http.StatusAccepted {
		t.Fatalf("old secret status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 1 {
		t.Fatalf("old secret publish calls = %d, want one", publisher.publishes)
	}

	writeRepoSecret(t, secretsDir, "octoba-webhooks", "new-secret")
	if err := handler.Reload(configPath, secretsDir); err != nil {
		t.Fatalf("Reload() error = %v", err)
	}

	response = serveWithSignature(handler, http.MethodPost, body, "push", sign("new-secret", body))
	if response.Code != http.StatusAccepted {
		t.Errorf("new secret status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 2 {
		t.Errorf("new secret publish calls = %d, want two", publisher.publishes)
	}

	response = serveWithSignature(handler, http.MethodPost, body, "push", sign("old-secret", body))
	if response.Code != http.StatusUnauthorized {
		t.Errorf("old secret after reload status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
	if publisher.publishes != 2 {
		t.Errorf("old secret after reload publish calls = %d, want two", publisher.publishes)
	}
}

func writeRepoSecret(t *testing.T, dir, name, value string) {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatalf("create repo secret directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "secret"), []byte(value), 0o600); err != nil {
		t.Fatalf("write repo secret: %v", err)
	}
}

func newTestHandler(publisher MessagePublisher) *Handler {
	return NewHandler(testSnapshot(), publisher, 0)
}

func testSnapshot() *Snapshot {
	return &Snapshot{
		Config: &Config{
			Repos: []Repo{
				{URI: "github.com/zon/octoba", Events: []string{"push"}, Secret: "octoba"},
				{URI: "github.com/zon/v1.0", Events: []string{"push"}, Secret: "octoba"},
				{URI: "gitlab.com/group/subgroup/project", Secret: "gitlab"},
			},
		},
		Secrets: map[string]string{
			"octoba": testSecret,
			"gitlab": testSecret,
		},
	}
}

func filterSnapshot(filters Filters) *Snapshot {
	return &Snapshot{
		Config: &Config{
			Repos: []Repo{
				{
					URI:     "github.com/zon/octoba",
					Events:  []string{"push", "issues"},
					Filters: filters,
					Secret:  "octoba",
				},
			},
		},
		Secrets: map[string]string{"octoba": testSecret},
	}
}

func serve(handler http.Handler, method, body, event string) *httptest.ResponseRecorder {
	return serveWithSignature(handler, method, body, event, sign(testSecret, body))
}

func serveWithSignature(
	handler http.Handler,
	method, body, event, signature string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "/", strings.NewReader(body))
	if event != "" {
		request.Header.Set("X-GitHub-Event", event)
	}
	if signature != "" {
		request.Header.Set("X-Hub-Signature-256", signature)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type handlerLogRecorder struct {
	mu      sync.Mutex
	builder strings.Builder
}

func (r *handlerLogRecorder) Write(data []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.builder.Write(data)
}

func (r *handlerLogRecorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.builder.String()
}

type failingBodyReader struct{}

func (failingBodyReader) Read([]byte) (int, error) {
	return 0, errors.New("read failed")
}

type fakeHandlerPublisher struct {
	mu        sync.Mutex
	err       error
	skipAck   bool
	publishes int
	messages  []*nats.Msg
}

func (p *fakeHandlerPublisher) PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.publishes++
	if p.err != nil {
		return nil, p.err
	}
	if p.skipAck {
		return nil, nil
	}
	p.messages = append(p.messages, message)
	return &nats.PubAck{Stream: "octoba", Sequence: uint64(len(p.messages))}, nil
}
