package config

import (
	"testing"

	"github.com/zon/octoba/internal/version"
)

func TestLoadDefaultsPublishImage(t *testing.T) {
	original := version.Version
	version.Version = "v1.2.3-d42"
	t.Cleanup(func() { version.Version = original })

	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", "namespace: shop\ntriggers:\n  orders.created:\n    command: [run]\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	image := set.Configs[0].PublishImage
	if image == nil {
		t.Fatal("publishImage = nil, want the plain Octoba image")
	}
	if image.Repository != DefaultPublishImageRepository {
		t.Errorf("publishImage repository = %q, want %q", image.Repository, DefaultPublishImageRepository)
	}
	if image.Tag != "1.2.3-d42" {
		t.Errorf("publishImage tag = %q, want %q", image.Tag, "1.2.3-d42")
	}
}

func TestLoadAcceptsPublishImageShorthand(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", "namespace: shop\npublishImage: ghcr.io/zon/octoba:1.2.3\ntriggers:\n  orders.created:\n    command: [run]\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	image := set.Configs[0].PublishImage
	if image == nil || image.Repository != "ghcr.io/zon/octoba" || image.Tag != "1.2.3" {
		t.Errorf("publishImage = %#v, want ghcr.io/zon/octoba:1.2.3", image)
	}
}

func TestLoadAcceptsPublishImageObject(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", "namespace: shop\npublishImage: {repository: registry.example.com/zon/octoba, tag: v2}\ntriggers:\n  orders.created:\n    command: [run]\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	image := set.Configs[0].PublishImage
	if image == nil || image.Repository != "registry.example.com/zon/octoba" || image.Tag != "v2" {
		t.Errorf("publishImage = %#v, want the object image", image)
	}
}

func TestLoadRejectsPublishImageWithoutRepository(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", "namespace: shop\npublishImage: {tag: v1}\ntriggers:\n  orders.created:\n    command: [run]\n")

	_, err := Load(root)
	configErr := requireConfigError(t, err)
	if configErr.File != ".octoba/config.yaml" {
		t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
	}
	if configErr.Field != "publishImage.repository" {
		t.Errorf("error field = %q, want %q", configErr.Field, "publishImage.repository")
	}
}

func TestLoadRejectsPublishImageInputMapping(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", "namespace: shop\npublishImage: {repository: \"{{body.x}}\"}\ntriggers:\n  orders.created:\n    command: [run]\n")

	_, err := Load(root)
	configErr := requireConfigError(t, err)
	if configErr.Field != "publishImage.repository" {
		t.Errorf("error field = %q, want %q", configErr.Field, "publishImage.repository")
	}
}
