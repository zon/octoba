//go:build seam

package work

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunSetsUpOCRConfigBeforeCommand(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	openCodePath := "/etc/opencode/opencode.json"
	ocrHome := filepath.Join(t.TempDir(), "ocr")
	files := newFakeFilesystem()
	files.files[openCodePath] = []byte(`{"providers":{"deepseek":{"settings":{"apiKey":"deepseek-key"}}}}`)
	runner := &fakeRunner{}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath:         writeConfig(t, "command: [ocr, scan]\nmodel: deepseek/deepseek-flash#high\nattempts: 1\n"),
		InputDir:           "/inputs",
		OpenCodeConfigPath: openCodePath,
		OCRHome:            ocrHome,
		Getenv:             workEnvironment(),
		Filesystem:         files,
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:  fakeClock{now: created},
		Runner: runner,
		Secret: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	data, ok := files.file(filepath.Join(ocrHome, "config.json"))
	if !ok {
		t.Fatalf("files = %v, want OCR config", files.paths())
	}
	for _, want := range []string{`"provider":"deepseek"`, `"model":"deepseek-flash"`, `"api_key":"deepseek-key"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("OCR config = %s, want it to contain %s", data, want)
		}
	}
	if runner.calls != 1 {
		t.Errorf("runner calls = %d, want one command", runner.calls)
	}
}

func TestRunOCRSetupFailureDoesNotRunCommand(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	openCodePath := "/etc/opencode/opencode.json"
	files := newFakeFilesystem()
	files.files[openCodePath] = []byte(`{"providers":{"anthropic":{"settings":{"apiKey":"anthropic-key"}}}}`)
	runner := &fakeRunner{}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath:         writeConfig(t, "command: [ocr, scan]\nmodel: deepseek/deepseek-flash\nattempts: 1\n"),
		InputDir:           "/inputs",
		OpenCodeConfigPath: openCodePath,
		OCRHome:            filepath.Join(t.TempDir(), "ocr"),
		Getenv:             workEnvironment(),
		Filesystem:         files,
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:  fakeClock{now: created},
		Runner: runner,
		Secret: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want an OCR setup failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if runner.calls != 0 {
		t.Errorf("runner calls = %d, want no command", runner.calls)
	}
}
