package bootstrap

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

type fakeNATS struct {
	version    string
	maxPayload int64
	stream     *nats.StreamInfo
	err        error
	closed     bool
}

func (f *fakeNATS) ServerVersion() string {
	return f.version
}

func (f *fakeNATS) MaxPayload() int64 {
	return f.maxPayload
}

func (f *fakeNATS) StreamInfo(string) (*nats.StreamInfo, error) {
	return f.stream, f.err
}

func (f *fakeNATS) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	return f.stream, f.err
}

func (f *fakeNATS) Close() {
	f.closed = true
}

func TestValidateNATS(t *testing.T) {
	const timeout = time.Hour

	stream := func(config nats.StreamConfig) *nats.StreamInfo {
		config.Name = "octoba"
		return &nats.StreamInfo{Config: config}
	}
	valid := nats.StreamConfig{
		Retention:  nats.LimitsPolicy,
		MaxAge:     24 * time.Hour,
		Duplicates: 2 * time.Hour,
	}

	tests := []struct {
		name    string
		version string
		stream  *nats.StreamInfo
		err     error
		wantErr []string
	}{
		{
			name:    "supported server",
			version: "2.15.4",
			stream:  stream(valid),
		},
		{
			name:    "newer server",
			version: "3.0.0",
			stream:  stream(valid),
		},
		{
			name:    "server without patch version",
			version: "2.16",
			stream:  stream(valid),
		},
		{
			name:    "old server",
			version: "2.9.11",
			stream:  stream(valid),
			wantErr: []string{"server version", "2.9.11", "2.15.4"},
		},
		{
			name:    "old server patch version",
			version: "2.15.3",
			stream:  stream(valid),
			wantErr: []string{"server version", "2.15.3", "2.15.4"},
		},
		{
			name:    "unparseable server version",
			version: "unknown",
			stream:  stream(valid),
			wantErr: []string{"server version", "unknown"},
		},
		{
			name:    "missing stream",
			version: "2.15.4",
			err:     nats.ErrStreamNotFound,
			wantErr: []string{"stream", "octoba"},
		},
		{
			name:    "interest retention",
			version: "2.15.4",
			stream:  stream(nats.StreamConfig{Retention: nats.InterestPolicy, MaxAge: 24 * time.Hour, Duplicates: 2 * time.Hour}),
			wantErr: []string{"retention"},
		},
		{
			name:    "work queue retention",
			version: "2.15.4",
			stream:  stream(nats.StreamConfig{Retention: nats.WorkQueuePolicy, MaxAge: 24 * time.Hour, Duplicates: 2 * time.Hour}),
			wantErr: []string{"retention"},
		},
		{
			name:    "max age equal to dispatch timeout",
			version: "2.15.4",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: timeout, Duplicates: timeout}),
			wantErr: []string{"max_age", "dispatch timeout"},
		},
		{
			name:    "max age shorter than dispatch timeout",
			version: "2.15.4",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 30 * time.Minute, Duplicates: timeout}),
			wantErr: []string{"max_age", "dispatch timeout"},
		},
		{
			name:    "unlimited max age",
			version: "2.15.4",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, Duplicates: 2 * time.Hour}),
		},
		{
			name:    "duplicate window shorter than dispatch timeout",
			version: "2.15.4",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 24 * time.Hour, Duplicates: 30 * time.Minute}),
			wantErr: []string{"duplicate_window", "dispatch timeout"},
		},
		{
			name:    "duplicate window equal to dispatch timeout",
			version: "2.15.4",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 24 * time.Hour, Duplicates: timeout}),
		},
		{
			name:    "duplicate window longer than max age",
			version: "2.15.4",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 2 * time.Hour, Duplicates: 3 * time.Hour}),
			wantErr: []string{"duplicate_window", "max_age"},
		},
		{
			name:    "duplicate window equal to max age",
			version: "2.15.4",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 2 * time.Hour, Duplicates: 2 * time.Hour}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeNATS{version: tt.version, stream: tt.stream, err: tt.err}

			err := ValidateNATS(client, "octoba", timeout)
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("ValidateNATS() error = nil, want error containing %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateNATS() error = %v", err)
			}
		})
	}
}

func TestValidateNATSWrapsLookupError(t *testing.T) {
	want := errors.New("connection lost")
	client := &fakeNATS{version: "2.15.4", err: want}

	err := ValidateNATS(client, "octoba", time.Hour)

	if !errors.Is(err, want) {
		t.Fatalf("ValidateNATS() error = %v, want it to wrap %v", err, want)
	}
}
