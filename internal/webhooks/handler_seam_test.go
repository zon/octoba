//go:build seam

package webhooks

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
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
			name:     "invalid event",
			snapshot: testSnapshot(),
			body:     `{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
			event:    "issues.opened",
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

func TestHandlerPublishesEvents(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	nestedBody := `{"repository":{"html_url":"https://gitlab.com/group/subgroup/project"}}`

	tests := []struct {
		name          string
		body          string
		event         string
		wantPublishes int
		wantSubject   string
	}{
		{
			name:          "push",
			body:          body,
			event:         "push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:          "event ignores case",
			body:          body,
			event:         "Push",
			wantPublishes: 1,
			wantSubject:   "github.zon/octoba.push",
		},
		{
			name:          "issues",
			body:          nestedBody,
			event:         "issues",
			wantPublishes: 1,
			wantSubject:   "github.group/subgroup/project.issues",
		},
		{
			name:          "missing event header",
			body:          body,
			event:         "",
			wantPublishes: 0,
		},
		{
			name:          "event with dot",
			body:          nestedBody,
			event:         "issues.opened",
			wantPublishes: 0,
		},
		{
			name:          "event with star",
			body:          nestedBody,
			event:         "issues.*",
			wantPublishes: 0,
		},
		{
			name:          "event with greater than",
			body:          nestedBody,
			event:         "issues.>",
			wantPublishes: 0,
		},
		{
			name:          "event with whitespace",
			body:          nestedBody,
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

func TestHandlerSelectsRouteByNormalizedURI(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Routes = []Route{{
		URI: "HTTPS://GitHub.com/Zon/Octoba.git/",
		Webhooks: []RouteWebhook{{
			Subject: "github.zon/octoba.pr-comment",
		}},
	}}
	publisher := &fakeHandlerPublisher{}
	handler := NewHandler(snapshot, publisher, 0)

	response := serve(
		handler,
		http.MethodPost,
		`{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
		"push",
	)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 1 || publisher.messages[0].Subject != "github.zon/octoba.pr-comment" {
		t.Fatalf("publishes = %d, subjects = %#v", publisher.publishes, publisher.messages)
	}
}

func TestHandlerIgnoresRouteWithoutRepoConfigEntry(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Config.Repos = []Repo{{URI: "github.com/zon/octoba", Secret: "octoba"}}
	snapshot.Routes = []Route{{
		URI: "github.com/zon/other",
		Webhooks: []RouteWebhook{{
			Subject: "github.zon/other.push",
		}},
	}}
	publisher := &fakeHandlerPublisher{}
	handler := NewHandler(snapshot, publisher, 0)

	response := serve(
		handler,
		http.MethodPost,
		`{"repository":{"html_url":"https://github.com/zon/other"}}`,
		"push",
	)

	if response.Code != http.StatusAccepted {
		t.Errorf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}
}

func TestHandlerReturnsAcceptedWithoutRoute(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Routes = nil
	publisher := &fakeHandlerPublisher{}
	handler := NewHandler(snapshot, publisher, 0)

	response := serve(
		handler,
		http.MethodPost,
		`{"repository":{"html_url":"https://github.com/zon/octoba"}}`,
		"push",
	)

	if response.Code != http.StatusAccepted {
		t.Errorf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}
}

func TestHandlerEvaluatesEachWebhookIndependently(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"},"ref":"refs/heads/main"}`
	tests := []struct {
		name       string
		webhooks   []RouteWebhook
		event      string
		body       string
		wantStatus int
		want       []string
	}{
		{
			name: "events filter each webhook",
			webhooks: []RouteWebhook{
				{Subject: "github.zon/octoba.push", Events: []string{"push"}},
				{Subject: "github.zon/octoba.issues", Events: []string{"issues"}},
			},
			event: "push",
			body:  body,
			want:  []string{"github.zon/octoba.push"},
		},
		{
			name: "filters filter each webhook",
			webhooks: []RouteWebhook{
				{
					Subject: "github.zon/octoba.main",
					Events:  []string{"push"},
					Filters: Filters{
						Require: []Filter{{Path: "ref", Values: []string{"refs/heads/main"}}},
					},
				},
				{
					Subject: "github.zon/octoba.release",
					Events:  []string{"push"},
					Filters: Filters{
						Require: []Filter{{Path: "ref", Values: []string{"refs/heads/release"}}},
					},
				},
			},
			event: "push",
			body:  body,
			want:  []string{"github.zon/octoba.main"},
		},
		{
			name: "empty events matches every event",
			webhooks: []RouteWebhook{
				{Subject: "github.zon/octoba.all"},
			},
			event: "issues",
			body:  body,
			want:  []string{"github.zon/octoba.all"},
		},
		{
			name: "events match without case sensitivity",
			webhooks: []RouteWebhook{
				{Subject: "github.zon/octoba.push", Events: []string{"Push"}},
			},
			event: "pUsH",
			body:  body,
			want:  []string{"github.zon/octoba.push"},
		},
		{
			name: "several webhooks match",
			webhooks: []RouteWebhook{
				{Subject: "github.zon/octoba.a"},
				{Subject: "github.zon/octoba.b", Events: []string{"push"}},
			},
			event: "push",
			body:  body,
			want:  []string{"github.zon/octoba.a", "github.zon/octoba.b"},
		},
		{
			name: "no matching webhook",
			webhooks: []RouteWebhook{
				{Subject: "github.zon/octoba.issues", Events: []string{"issues"}},
			},
			event: "push",
			body:  body,
		},
		{
			name: "failed filter matches nothing",
			webhooks: []RouteWebhook{
				{
					Subject: "github.zon/octoba.release",
					Filters: Filters{
						Require: []Filter{{Path: "ref", Values: []string{"refs/heads/release"}}},
					},
				},
			},
			event: "push",
			body:  body,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := testSnapshot()
			snapshot.Routes = []Route{{
				URI:      "github.com/zon/octoba",
				Webhooks: tt.webhooks,
			}}
			publisher := &fakeHandlerPublisher{}
			handler := NewHandler(snapshot, publisher, 0)

			response := serve(handler, http.MethodPost, tt.body, tt.event)

			if response.Code != http.StatusAccepted {
				t.Errorf("status = %d, want %d", response.Code, http.StatusAccepted)
			}
			if len(publisher.messages) != len(tt.want) {
				t.Fatalf("published subjects = %#v, want %v", publisher.subjects(), tt.want)
			}
			for index, subject := range tt.want {
				message := publisher.messages[index]
				if message.Subject != subject {
					t.Errorf("message %d subject = %q, want %q", index, message.Subject, subject)
				}
				if string(message.Data) != tt.body {
					t.Errorf("message %d data = %q, want raw body %q", index, message.Data, tt.body)
				}
				if got := message.Header.Get("X-GitHub-Event"); got != tt.event {
					t.Errorf("message %d X-GitHub-Event = %q, want %q", index, got, tt.event)
				}
				if values := message.Header.Values("X-Other"); len(values) != 0 {
					t.Errorf("message %d X-Other = %v, want it dropped", index, values)
				}
			}
		})
	}
}

func TestHandlerPublishesToEveryMatchingWebhookSubject(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	snapshot := testSnapshot()
	snapshot.Routes = []Route{{
		URI: "github.com/zon/octoba",
		Webhooks: []RouteWebhook{
			{Subject: "github.zon/octoba.a", Events: []string{"push"}},
			{Subject: "github.zon/octoba.b", Events: []string{"push"}},
			{Subject: "github.zon/octoba.c", Events: []string{"issues"}},
		},
	}}
	publisher := &fakeHandlerPublisher{}
	handler := NewHandler(snapshot, publisher, 0)

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.Header.Set("X-Hub-Signature-256", sign(testSecret, body))
	request.Header.Set("X-GitHub-Event", "push")
	request.Header.Set("X-GitHub-Delivery", "delivery-1")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "GitHub-Hookshot/test")
	request.Header.Set("X-Other", "drop")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if got := publisher.subjects(); !reflect.DeepEqual(got, []string{"github.zon/octoba.a", "github.zon/octoba.b"}) {
		t.Fatalf("published subjects = %#v, want both matching subjects", got)
	}
	for _, message := range publisher.messages {
		if string(message.Data) != body {
			t.Errorf("data = %q, want raw body", message.Data)
		}
		for key, value := range map[string]string{
			"X-GitHub-Event":    "push",
			"X-GitHub-Delivery": "delivery-1",
			"Content-Type":      "application/json",
			"User-Agent":        "GitHub-Hookshot/test",
		} {
			if got := message.Header.Get(key); got != value {
				t.Errorf("%s = %q, want %q", key, got, value)
			}
		}
		if values := message.Header.Values("X-Other"); len(values) != 0 {
			t.Errorf("X-Other = %v, want it dropped", values)
		}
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

func TestHandlerSetsMessageIDFromDeliveryAndSubject(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	snapshot := testSnapshot()
	snapshot.Routes = []Route{{
		URI: "github.com/zon/octoba",
		Webhooks: []RouteWebhook{
			{Subject: "github.zon/octoba.a", Events: []string{"push"}},
			{Subject: "github.zon/octoba.b", Events: []string{"push"}},
		},
	}}
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.Header.Set("X-Hub-Signature-256", sign(testSecret, body))
	request.Header.Set("X-GitHub-Event", "push")
	request.Header.Set("X-GitHub-Delivery", "delivery-1")

	publisher := &fakeHandlerPublisher{}
	response := httptest.NewRecorder()
	NewHandler(snapshot, publisher, 0).ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 2 {
		t.Fatalf("publish calls = %d, want two", publisher.publishes)
	}

	ids := make(map[string]string, len(publisher.messages))
	for _, message := range publisher.messages {
		id := message.Header.Get(nats.MsgIdHdr)
		if id == "" {
			t.Fatalf("subject %q has no %s", message.Subject, nats.MsgIdHdr)
		}
		if id == "delivery-1" {
			t.Errorf("subject %q %s = %q, want it to include the target subject", message.Subject, nats.MsgIdHdr, id)
		}
		ids[message.Subject] = id
	}
	if ids["github.zon/octoba.a"] == ids["github.zon/octoba.b"] {
		t.Errorf("message IDs are equal: %q", ids["github.zon/octoba.a"])
	}
	if got := webhookMessageID("delivery-1", "github.zon/octoba.a"); got != ids["github.zon/octoba.a"] {
		t.Errorf("webhookMessageID() = %q, want %q", got, ids["github.zon/octoba.a"])
	}
	if got := webhookMessageID("delivery-2", "github.zon/octoba.a"); got == ids["github.zon/octoba.a"] {
		t.Errorf("webhookMessageID() = %q, want it to depend on the delivery", got)
	}
	if got := webhookMessageID("delivery-1", "github.zon/octoba.b"); got == ids["github.zon/octoba.a"] {
		t.Errorf("webhookMessageID() = %q, want it to depend on the subject", got)
	}
}

func TestHandlerSuppressesRedeliveryToSameSubject(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	publisher := &fakeHandlerPublisher{}
	handler := newTestHandler(publisher)

	for range 2 {
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		request.Header.Set("X-Hub-Signature-256", sign(testSecret, body))
		request.Header.Set("X-GitHub-Event", "push")
		request.Header.Set("X-GitHub-Delivery", "delivery-1")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
		}
	}

	if len(publisher.messages) != 1 {
		t.Fatalf("stored messages = %d, want 1 after a redelivery", len(publisher.messages))
	}
}

func TestHandlerRetriesAfterPartialPublishFailure(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	snapshot := testSnapshot()
	snapshot.Routes = []Route{{
		URI: "github.com/zon/octoba",
		Webhooks: []RouteWebhook{
			{Subject: "github.zon/octoba.a", Events: []string{"push"}},
			{Subject: "github.zon/octoba.b", Events: []string{"push"}},
		},
	}}
	publisher := &fakeHandlerPublisher{
		failSubjects: map[string]error{"github.zon/octoba.b": errors.New("publish failed")},
	}
	handler := NewHandler(snapshot, publisher, 0)

	send := func() *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		request.Header.Set("X-Hub-Signature-256", sign(testSecret, body))
		request.Header.Set("X-GitHub-Event", "push")
		request.Header.Set("X-GitHub-Delivery", "delivery-1")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	if response := send(); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("first status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	if got := publisher.subjects(); !reflect.DeepEqual(got, []string{"github.zon/octoba.a"}) {
		t.Fatalf("stored subjects = %#v, want only the first subject", got)
	}

	delete(publisher.failSubjects, "github.zon/octoba.b")
	publisher.attempts = nil
	if response := send(); response.Code != http.StatusAccepted {
		t.Fatalf("retry status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if got := publisher.attempts; !reflect.DeepEqual(got, []string{"github.zon/octoba.b"}) {
		t.Fatalf("retry publish attempts = %#v, want only the second subject", got)
	}
	if got := publisher.subjects(); !reflect.DeepEqual(got, []string{"github.zon/octoba.a", "github.zon/octoba.b"}) {
		t.Fatalf("stored subjects after retry = %#v, want each subject once", got)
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

func TestHandlerPublishesWithRequestContext(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request = request.WithContext(ctx)
	request.Header.Set("X-Hub-Signature-256", sign(testSecret, body))
	request.Header.Set("X-GitHub-Event", "push")

	publisher := &fakeHandlerPublisher{}
	response := httptest.NewRecorder()
	newTestHandler(publisher).ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if publisher.publishes != 1 {
		t.Fatalf("publish calls = %d, want one", publisher.publishes)
	}
	if len(publisher.contexts) != 1 || publisher.contexts[0] != ctx {
		t.Errorf("publish context = %v, want request context", publisher.contexts)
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

func TestHandlerReturnsServiceUnavailableWhenAnyMessageIsNotStored(t *testing.T) {
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	snapshot := testSnapshot()
	snapshot.Routes = []Route{{
		URI: "github.com/zon/octoba",
		Webhooks: []RouteWebhook{
			{Subject: "github.zon/octoba.a", Events: []string{"push"}},
			{Subject: "github.zon/octoba.b", Events: []string{"push"}},
		},
	}}
	publisher := &fakeHandlerPublisher{
		failSubjects: map[string]error{"github.zon/octoba.b": errors.New("publish failed")},
	}
	handler := NewHandler(snapshot, publisher, 0)

	response := serve(handler, http.MethodPost, body, "push")

	if response.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	if got := publisher.attempts; !reflect.DeepEqual(got, []string{"github.zon/octoba.a", "github.zon/octoba.b"}) {
		t.Errorf("publish attempts = %#v, want both subjects", got)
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
`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	writeRoutesFile(t, dir, "github.com/zon/octoba", "github.zon/octoba.push")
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

func TestHandlerReloadAcceptsNewRoutes(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ConfigFilename)
	secretsDir := filepath.Join(dir, "repos")

	config := `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	writeRoutesFile(t, dir, "github.com/zon/octoba", "github.zon/octoba.old")
	writeRepoSecret(t, secretsDir, "octoba-webhooks", testSecret)

	snapshot, err := LoadSnapshot(configPath, secretsDir)
	if err != nil {
		t.Fatalf("LoadSnapshot() error = %v", err)
	}
	publisher := &fakeHandlerPublisher{}
	handler := NewHandler(snapshot, publisher, 0)
	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`

	if response := serve(handler, http.MethodPost, body, "push"); response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	if got := publisher.messages[0].Subject; got != "github.zon/octoba.old" {
		t.Fatalf("subject = %q, want old route", got)
	}

	writeRoutesFile(t, dir, "github.com/zon/octoba", "github.zon/octoba.new")
	if err := handler.Reload(configPath, secretsDir); err != nil {
		t.Fatalf("Reload() error = %v", err)
	}

	if response := serve(handler, http.MethodPost, body, "push"); response.Code != http.StatusAccepted {
		t.Errorf("status after reload = %d, want %d", response.Code, http.StatusAccepted)
	}
	if got := publisher.messages[1].Subject; got != "github.zon/octoba.new" {
		t.Errorf("subject after reload = %q, want new route", got)
	}
}

func writeRoutesFile(t *testing.T, dir, uri, subject string) {
	t.Helper()

	routes := "routes:\n" +
		"  - uri: " + uri + "\n" +
		"    webhooks:\n" +
		"      - subject: " + subject + "\n"
	if err := os.WriteFile(filepath.Join(dir, RoutesConfigMapKey), []byte(routes), 0o600); err != nil {
		t.Fatalf("write routes: %v", err)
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
				{URI: "github.com/zon/octoba", Secret: "octoba"},
				{URI: "github.com/zon/v1.0", Secret: "octoba"},
				{URI: "gitlab.com/group/subgroup/project", Secret: "gitlab"},
			},
		},
		Routes: []Route{
			{
				URI: "github.com/zon/octoba",
				Webhooks: []RouteWebhook{
					{Subject: "github.zon/octoba.push", Events: []string{"push"}},
					{Subject: "github.zon/octoba.issues", Events: []string{"issues"}},
				},
			},
			{
				URI: "github.com/zon/v1.0",
				Webhooks: []RouteWebhook{
					{Subject: "github.zon/v1%2E0.push", Events: []string{"push"}},
				},
			},
			{
				URI: "gitlab.com/group/subgroup/project",
				Webhooks: []RouteWebhook{
					{Subject: "github.group/subgroup/project.push", Events: []string{"push"}},
					{Subject: "github.group/subgroup/project.issues", Events: []string{"issues"}},
				},
			},
		},
		Secrets: map[string]string{
			"octoba": testSecret,
			"gitlab": testSecret,
		},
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
	mu           sync.Mutex
	err          error
	skipAck      bool
	failSubjects map[string]error
	attempts     []string
	publishes    int
	messages     []*nats.Msg
	messageIDs   map[string]struct{}
	contexts     []context.Context
}

func (p *fakeHandlerPublisher) subjects() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	subjects := make([]string, 0, len(p.messages))
	for _, message := range p.messages {
		subjects = append(subjects, message.Subject)
	}
	return subjects
}

func (p *fakeHandlerPublisher) PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error) {
	var ctx context.Context
	for _, option := range options {
		if contextOption, ok := option.(nats.ContextOpt); ok {
			ctx = contextOption.Context
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.publishes++
	p.attempts = append(p.attempts, message.Subject)
	p.contexts = append(p.contexts, ctx)
	if p.err != nil {
		return nil, p.err
	}
	if err := p.failSubjects[message.Subject]; err != nil {
		return nil, err
	}
	if p.skipAck {
		return nil, nil
	}
	id := message.Header.Get(nats.MsgIdHdr)
	if id != "" {
		if p.messageIDs == nil {
			p.messageIDs = make(map[string]struct{})
		}
		if _, duplicate := p.messageIDs[id]; duplicate {
			return &nats.PubAck{Duplicate: true}, nil
		}
		p.messageIDs[id] = struct{}{}
	}
	p.messages = append(p.messages, message)
	return &nats.PubAck{Stream: "octoba", Sequence: uint64(len(p.messages))}, nil
}
