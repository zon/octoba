package dispatcher

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDispatchDeadLetterIDIncludesKind(t *testing.T) {
	deadLetter := DispatchDeadLetter{
		Config:    Config{Epoch: "2026-12-02T12:00:00Z"},
		Stream:    "octoba",
		Message:   Message{Sequence: 42},
		Workflow:  "orders-created",
		Namespace: "orders",
	}
	untagged := strings.Join([]string{
		"octoba",
		"2026-12-02T12:00:00Z",
		"42",
		"orders",
		"orders-created",
		DeadLetterPhaseDispatch,
	}, "\x00")
	sum := sha256.Sum256([]byte(untagged))
	if got, want := dispatchDeadLetterID(deadLetter), hex.EncodeToString(sum[:]); got == want {
		t.Errorf("dispatchDeadLetterID() = %q, want a kind tag before hashing", got)
	}
}

func TestRenderDispatchDeadLetterSanitizesErrorHeader(t *testing.T) {
	rawError := "admission webhook denied:\nfield is invalid\r\ntry again"
	message := RenderDispatchDeadLetter(DispatchDeadLetter{
		Config: Config{
			Epoch: "2026-12-02T12:00:00Z",
			Workflows: map[string]WorkflowConfig{
				"orders-created": {Namespace: "orders", DeadLetter: "orders.failed"},
			},
		},
		Stream:    "octoba",
		Message:   Message{Subject: "orders.created", Data: []byte(`{"order":123}`)},
		Workflow:  "orders-created",
		Namespace: "orders",
		Attempt:   1,
		Error:     errors.New(rawError),
		Time:      time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
	}, 1<<20)

	var envelope DeadLetterEnvelope
	if err := json.Unmarshal(message.Data, &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if envelope.Failure.Error != rawError {
		t.Errorf("envelope error = %q, want the full text %q", envelope.Failure.Error, rawError)
	}
	header := message.Header.Get(deadLetterHeaderPrefix + "Error")
	if strings.ContainsAny(header, "\r\n") {
		t.Errorf("Octoba-Error = %q, want no CR or LF", header)
	}
	if !strings.Contains(header, "admission webhook denied:") || !strings.Contains(header, "try again") {
		t.Errorf("Octoba-Error = %q, want the error content", header)
	}
}

func TestRenderDispatchDeadLetterCapsErrorHeader(t *testing.T) {
	rawError := strings.Repeat("x", deadLetterErrorHeaderLimit+100)
	message := RenderDispatchDeadLetter(DispatchDeadLetter{
		Config: Config{
			Epoch: "2026-12-02T12:00:00Z",
			Workflows: map[string]WorkflowConfig{
				"orders-created": {Namespace: "orders", DeadLetter: "orders.failed"},
			},
		},
		Stream:    "octoba",
		Message:   Message{Subject: "orders.created", Data: []byte(`{"order":123}`)},
		Workflow:  "orders-created",
		Namespace: "orders",
		Attempt:   1,
		Error:     errors.New(rawError),
		Time:      time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
	}, 1<<20)

	var envelope DeadLetterEnvelope
	if err := json.Unmarshal(message.Data, &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if envelope.Failure.Error != rawError {
		t.Errorf("envelope error length = %d, want the full %d bytes", len(envelope.Failure.Error), len(rawError))
	}
	header := message.Header.Get(deadLetterHeaderPrefix + "Error")
	if len(header) != deadLetterErrorHeaderLimit {
		t.Errorf("Octoba-Error length = %d, want %d", len(header), deadLetterErrorHeaderLimit)
	}
}
