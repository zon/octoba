package config

import "testing"

func TestLoadAcceptsImageShorthand(t *testing.T) {
	tests := []struct {
		name     string
		image    string
		wantRepo string
		wantTag  string
	}{
		{
			name:     "repository and tag",
			image:    "ghcr.io/zon/octoba:1.2.3",
			wantRepo: "ghcr.io/zon/octoba",
			wantTag:  "1.2.3",
		},
		{
			name:     "repository only",
			image:    "ghcr.io/zon/octoba",
			wantRepo: "ghcr.io/zon/octoba",
		},
		{
			name:     "registry port without tag",
			image:    "registry.example.com:5000/zon/octoba",
			wantRepo: "registry.example.com:5000/zon/octoba",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nimage: "+tt.image+"\nworkflows:\n  orders.created:\n    command: [run]\n")

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			config := set.Configs[0]
			if config.Image == nil {
				t.Fatal("image = nil, want the top-level image")
			}
			if config.Image.Repository != tt.wantRepo {
				t.Errorf("image repository = %q, want %q", config.Image.Repository, tt.wantRepo)
			}
			if config.Image.Tag != tt.wantTag {
				t.Errorf("image tag = %q, want %q", config.Image.Tag, tt.wantTag)
			}
			workflow := config.Workflows["orders.created"]
			if workflow.Image != config.Image {
				t.Errorf("workflow image = %#v, want the top-level image", workflow.Image)
			}
		})
	}
}

func TestLoadAcceptsWorkflowImageShorthand(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
image: ghcr.io/zon/octoba:1.2.3
workflows:
  orders.created:
    command: [run]
    image: registry.example.com/zon/review:v2
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	image := set.Configs[0].Workflows["orders.created"].Image
	if image.Repository != "registry.example.com/zon/review" || image.Tag != "v2" {
		t.Errorf("workflow image = %#v, want the workflow shorthand", image)
	}
}

func TestLoadAcceptsRepositoryShorthand(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - github.com/zon/octoba
workflows:
  orders.created:
    command: [run]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	repos := set.Configs[0].Repos
	if len(repos) != 1 {
		t.Fatalf("repos = %d, want 1", len(repos))
	}
	if repos[0].URI != "github.com/zon/octoba" {
		t.Errorf("repo URI = %q, want %q", repos[0].URI, "github.com/zon/octoba")
	}
	if repos[0].Dir != "octoba" {
		t.Errorf("repo dir = %q, want %q", repos[0].Dir, "octoba")
	}
	if repos[0].Transport != SSHTransport {
		t.Errorf("repo transport = %q, want %q", repos[0].Transport, SSHTransport)
	}
}

func TestLoadAcceptsSecretShorthand(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
secrets:
  - shared
workflows:
  orders.created:
    command: [run]
    secrets:
      - orders-token
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	config := set.Configs[0]
	if len(config.Secrets) != 1 || config.Secrets[0].Name != "shared" {
		t.Fatalf("top-level secrets = %#v, want shared", config.Secrets)
	}
	if got := config.Secrets[0].Destination(); got != "/etc/octoba/secrets/shared" {
		t.Errorf("top-level secret destination = %q", got)
	}

	workflow := config.Workflows["orders.created"]
	if len(workflow.Secrets) != 2 {
		t.Fatalf("workflow secrets = %#v, want the top-level and workflow entries", workflow.Secrets)
	}
	if workflow.Secrets[1].Name != "orders-token" {
		t.Errorf("workflow secret name = %q, want %q", workflow.Secrets[1].Name, "orders-token")
	}
	if got := workflow.Secrets[1].Destination(); got != "/etc/octoba/secrets/orders-token" {
		t.Errorf("workflow secret destination = %q", got)
	}
}

func TestLoadAcceptsOutputAndDeadLetterShorthands(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
deadLetter: orders.failed
workflows:
  orders.created:
    command: [run]
    out:
      - review.created
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	workflow := set.Configs[0].Workflows["orders.created"]
	if workflow.DeadLetter == nil {
		t.Fatal("deadLetter = nil, want the top-level shorthand")
	}
	if workflow.DeadLetter.Subject != "orders.failed" || workflow.DeadLetter.Attempts != 1 {
		t.Errorf("deadLetter = %#v, want orders.failed with one attempt", workflow.DeadLetter)
	}
	if len(workflow.Out) != 1 {
		t.Fatalf("outputs = %d, want 1", len(workflow.Out))
	}
	if workflow.Out[0].Subject != "review.created" {
		t.Errorf("output subject = %q, want %q", workflow.Out[0].Subject, "review.created")
	}
	if workflow.Out[0].Env != "OUTPUT_REVIEW_CREATED" {
		t.Errorf("output environment = %q, want %q", workflow.Out[0].Env, "OUTPUT_REVIEW_CREATED")
	}
}
