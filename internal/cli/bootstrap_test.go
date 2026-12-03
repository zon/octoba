package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBootstrapFlags(t *testing.T) {
	required := []string{
		"--nats-url", "nats://nats.octoba.svc:4222",
		"--image-repository", "ghcr.io/zon/octoba",
		"--image-tag", "1.0.0",
	}

	tests := []struct {
		name string
		args []string
		want bootstrapOptions
	}{
		{
			name: "defaults",
			args: required,
			want: bootstrapOptions{
				Namespace:        "octoba",
				NATSURL:          "nats://nats.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       "octoba",
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "1.0.0",
			},
		},
		{
			name: "every flag",
			args: []string{
				"--context", "kind-test",
				"--namespace", "flows",
				"--nats-url", "nats://nats.flows.svc:4222",
				"--nats-secret", "credentials",
				"--nats-stream", "orders",
				"--nats-max-payload", "512K",
				"--dispatch-attempts", "3",
				"--dispatch-timeout", "30m",
				"--workflow-ttl", "24h",
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "2.0.0",
			},
			want: bootstrapOptions{
				Context:          "kind-test",
				Namespace:        "flows",
				NATSURL:          "nats://nats.flows.svc:4222",
				NATSSecret:       "credentials",
				NATSStream:       "orders",
				NATSMaxPayload:   quantity("512k"),
				DispatchAttempts: 3,
				DispatchTimeout:  30 * time.Minute,
				WorkflowTTL:      24 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "2.0.0",
			},
		},
		{
			name: "short namespace flag",
			args: append([]string{"-n", "flows"}, required...),
			want: bootstrapOptions{
				Namespace:        "flows",
				NATSURL:          "nats://nats.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       "octoba",
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "1.0.0",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var app App
			parser, err := kong.New(
				&app,
				kong.Name("octoba"),
				kong.Exit(func(int) {}),
			)
			if err != nil {
				t.Fatalf("kong.New() error = %v", err)
			}

			args := append([]string{"bootstrap"}, tt.args...)
			if _, err := parser.Parse(args); err != nil {
				t.Fatalf("Parse(%v) error = %v", args, err)
			}

			got, err := app.Bootstrap.options()
			if err != nil {
				t.Fatalf("options() error = %v", err)
			}
			assertBootstrapOptions(t, got, tt.want)
		})
	}
}

func TestBootstrapHelpShowsFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"bootstrap", "--help"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	for _, flag := range []string{
		"--context",
		"--namespace",
		"--nats-url",
		"--nats-secret",
		"--nats-stream",
		"--nats-max-payload",
		"--dispatch-attempts",
		"--dispatch-timeout",
		"--workflow-ttl",
		"--image-repository",
		"--image-tag",
	} {
		if !strings.Contains(stdout.String(), flag) {
			t.Errorf("bootstrap help does not list %q:\n%s", flag, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("bootstrap help wrote to stderr:\n%s", stderr.String())
	}
}

func TestBootstrapFlagErrors(t *testing.T) {
	required := []string{
		"--nats-url", "nats://nats.octoba.svc:4222",
		"--image-repository", "ghcr.io/zon/octoba",
		"--image-tag", "1.0.0",
	}

	tests := []struct {
		name string
		args []string
		flag string
	}{
		{
			name: "missing nats url",
			args: []string{
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "1.0.0",
			},
			flag: "--nats-url",
		},
		{
			name: "missing nats url value",
			args: []string{
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "1.0.0",
				"--nats-url",
			},
			flag: "--nats-url",
		},
		{
			name: "missing image repository",
			args: []string{
				"--nats-url", "nats://nats.octoba.svc:4222",
				"--image-tag", "1.0.0",
			},
			flag: "--image-repository",
		},
		{
			name: "missing image tag",
			args: []string{
				"--nats-url", "nats://nats.octoba.svc:4222",
				"--image-repository", "ghcr.io/zon/octoba",
			},
			flag: "--image-tag",
		},
		{
			name: "missing namespace value",
			args: append(required, "--namespace="),
			flag: "--namespace",
		},
		{
			name: "missing stream value",
			args: append(required, "--nats-stream="),
			flag: "--nats-stream",
		},
		{
			name: "invalid attempt count",
			args: append(required, "--dispatch-attempts", "many"),
			flag: "--dispatch-attempts",
		},
		{
			name: "zero attempt count",
			args: append(required, "--dispatch-attempts", "0"),
			flag: "--dispatch-attempts",
		},
		{
			name: "missing attempt count value",
			args: append(required, "--dispatch-attempts="),
			flag: "--dispatch-attempts",
		},
		{
			name: "invalid quantity",
			args: append(required, "--nats-max-payload", "large"),
			flag: "--nats-max-payload",
		},
		{
			name: "invalid dispatch timeout",
			args: append(required, "--dispatch-timeout", "soon"),
			flag: "--dispatch-timeout",
		},
		{
			name: "missing dispatch timeout value",
			args: append(required, "--dispatch-timeout="),
			flag: "--dispatch-timeout",
		},
		{
			name: "invalid workflow ttl",
			args: append(required, "--workflow-ttl", "forever"),
			flag: "--workflow-ttl",
		},
		{
			name: "missing workflow ttl value",
			args: append(required, "--workflow-ttl="),
			flag: "--workflow-ttl",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run(append([]string{"bootstrap"}, tt.args...), &stdout, &stderr)

			if code == 0 {
				t.Fatalf("Run() = 0, want non-zero; stdout: %s", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.flag) {
				t.Errorf("error does not name %q:\n%s", tt.flag, stderr.String())
			}
		})
	}
}

func TestBootstrapReadsNATSSecret(t *testing.T) {
	tests := []struct {
		name    string
		secrets []runtime.Object
		secret  string
		wantErr []string
	}{
		{
			name:    "missing secret",
			secret:  "missing",
			wantErr: []string{"missing"},
		},
		{
			name: "conflicting auth methods",
			secrets: []runtime.Object{&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
				Data: map[string][]byte{
					"username": []byte("octoba"),
					"token":    []byte("secret"),
				},
			}},
			secret:  "nats",
			wantErr: []string{"basic", "token"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(tt.secrets...)
			options := bootstrapOptions{
				Namespace:  "octoba",
				NATSURL:    "nats://nats.octoba.svc:4222",
				NATSSecret: tt.secret,
			}

			err := bootstrapCluster(context.Background(), client, options)

			if err == nil {
				t.Fatalf("bootstrapCluster() error = nil, want error containing %v", tt.wantErr)
			}
			for _, part := range tt.wantErr {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
		})
	}
}

func TestBootstrapValidatesNATS(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
		Data:       map[string][]byte{"token": []byte("secret")},
	}

	tests := []struct {
		name    string
		version string
		stream  *nats.StreamInfo
		err     error
		wantErr []string
	}{
		{
			name:    "old server",
			version: "2.9.0",
			stream:  validStream(),
			wantErr: []string{"server version", "2.10"},
		},
		{
			name:    "missing stream",
			version: "2.10.0",
			err:     nats.ErrStreamNotFound,
			wantErr: []string{"stream", "octoba"},
		},
		{
			name:    "unsupported retention",
			version: "2.10.0",
			stream:  &nats.StreamInfo{Config: nats.StreamConfig{Retention: nats.InterestPolicy, MaxAge: 24 * time.Hour, Duplicates: 2 * time.Hour}},
			wantErr: []string{"retention"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(secret)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				return &cliFakeNATS{version: tt.version, stream: tt.stream, err: tt.err}, nil
			}
			options := bootstrapOptions{
				Namespace:       "octoba",
				NATSURL:         "nats://nats.octoba.svc:4222",
				NATSSecret:      "nats",
				NATSStream:      "octoba",
				DispatchTimeout: time.Hour,
			}

			err := bootstrapClusterWith(context.Background(), client, connect, options)

			if err == nil {
				t.Fatalf("bootstrapClusterWith() error = nil, want error containing %v", tt.wantErr)
			}
			for _, part := range tt.wantErr {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
		})
	}
}

func validStream() *nats.StreamInfo {
	return &nats.StreamInfo{Config: nats.StreamConfig{
		Name:       "octoba",
		Retention:  nats.LimitsPolicy,
		MaxAge:     24 * time.Hour,
		Duplicates: 2 * time.Hour,
	}}
}

type cliFakeNATS struct {
	version string
	stream  *nats.StreamInfo
	err     error
}

func (f *cliFakeNATS) ServerVersion() string {
	return f.version
}

func (f *cliFakeNATS) StreamInfo(string) (*nats.StreamInfo, error) {
	return f.stream, f.err
}

func (f *cliFakeNATS) Close() {}

func assertBootstrapOptions(t *testing.T, got, want bootstrapOptions) {
	t.Helper()

	if got.Context != want.Context {
		t.Errorf("Context = %q, want %q", got.Context, want.Context)
	}
	if got.Namespace != want.Namespace {
		t.Errorf("Namespace = %q, want %q", got.Namespace, want.Namespace)
	}
	if got.NATSURL != want.NATSURL {
		t.Errorf("NATSURL = %q, want %q", got.NATSURL, want.NATSURL)
	}
	if got.NATSSecret != want.NATSSecret {
		t.Errorf("NATSSecret = %q, want %q", got.NATSSecret, want.NATSSecret)
	}
	if got.NATSStream != want.NATSStream {
		t.Errorf("NATSStream = %q, want %q", got.NATSStream, want.NATSStream)
	}
	if !quantityEqual(got.NATSMaxPayload, want.NATSMaxPayload) {
		t.Errorf("NATSMaxPayload = %v, want %v", got.NATSMaxPayload, want.NATSMaxPayload)
	}
	if got.DispatchAttempts != want.DispatchAttempts {
		t.Errorf("DispatchAttempts = %d, want %d", got.DispatchAttempts, want.DispatchAttempts)
	}
	if got.DispatchTimeout != want.DispatchTimeout {
		t.Errorf("DispatchTimeout = %s, want %s", got.DispatchTimeout, want.DispatchTimeout)
	}
	if got.WorkflowTTL != want.WorkflowTTL {
		t.Errorf("WorkflowTTL = %s, want %s", got.WorkflowTTL, want.WorkflowTTL)
	}
	if got.ImageRepository != want.ImageRepository {
		t.Errorf("ImageRepository = %q, want %q", got.ImageRepository, want.ImageRepository)
	}
	if got.ImageTag != want.ImageTag {
		t.Errorf("ImageTag = %q, want %q", got.ImageTag, want.ImageTag)
	}
}

func quantity(value string) *resource.Quantity {
	parsed := resource.MustParse(value)
	return &parsed
}

func quantityEqual(got, want *resource.Quantity) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return got.Cmp(*want) == 0
}
