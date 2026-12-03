//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultReleaseImageRepository = "ghcr.io/zon/octoba"
	releaseContainerfile          = "Containerfile"
	workContainerfile             = "Containerfile.work"
)

const (
	imageBuildTimeout = 20 * time.Minute
	imageLoadTimeout  = 10 * time.Minute
)

var (
	e2eReleaseImage imageReference
	e2eWorkImage    imageReference
)

type imageReference struct {
	repository string
	tag        string
}

func (i imageReference) String() string {
	return i.repository + ":" + i.tag
}

func (i imageReference) withTag(tag string) imageReference {
	i.tag = tag
	return i
}

func resolveImageEnvironment() (release, work imageReference, releasePrebuilt, workPrebuilt bool) {
	repository := strings.TrimSpace(os.Getenv("OCTOBA_E2E_IMAGE_REPOSITORY"))
	tag := strings.TrimSpace(os.Getenv("OCTOBA_E2E_IMAGE_TAG"))
	releasePrebuilt = repository != "" && tag != ""

	if repository == "" {
		repository = defaultReleaseImageRepository
	}
	if tag == "" {
		tag = defaultImageTag()
	}
	release = imageReference{repository: repository, tag: tag}

	workRepository := strings.TrimSpace(os.Getenv("OCTOBA_E2E_WORK_IMAGE_REPOSITORY"))
	workTag := strings.TrimSpace(os.Getenv("OCTOBA_E2E_WORK_IMAGE_TAG"))
	workPrebuilt = workRepository != "" && workTag != ""

	if workRepository == "" {
		workRepository = repository + "-work"
	}
	if workTag == "" {
		workTag = tag
	}
	work = imageReference{repository: workRepository, tag: workTag}
	return release, work, releasePrebuilt, workPrebuilt
}

func defaultImageTag() string {
	return fmt.Sprintf("e2e-%d", os.Getpid())
}

func ensureImages(c cluster, root string) error {
	release, work, releasePrebuilt, workPrebuilt := resolveImageEnvironment()
	e2eReleaseImage = release
	e2eWorkImage = work

	if !releasePrebuilt {
		fmt.Fprintf(os.Stderr, "Building release image %s\n", release)
		if err := buildImage(root, releaseBuildArgs(root, release)); err != nil {
			return err
		}
	}
	if !workPrebuilt {
		fmt.Fprintf(os.Stderr, "Building work image %s\n", work)
		if err := buildImage(root, workBuildArgs(root, release, work)); err != nil {
			return err
		}
	}

	for _, image := range []imageReference{release, work} {
		fmt.Fprintf(os.Stderr, "Loading image %s\n", image)
		if err := loadImage(c, image); err != nil {
			return err
		}
	}
	return nil
}

func releaseBuildArgs(root string, image imageReference) []string {
	version := strings.TrimSpace(os.Getenv("VERSION"))
	if version == "" {
		version = "dev"
	}
	return []string{
		"build",
		"--platform", "linux/amd64",
		"--file", filepath.Join(root, releaseContainerfile),
		"--build-arg", "VERSION=" + version,
		"--tag", image.String(),
		root,
	}
}

func workBuildArgs(root string, release, work imageReference) []string {
	return []string{
		"build",
		"--platform", "linux/amd64",
		"--file", filepath.Join(root, "e2e", workContainerfile),
		"--build-arg", "RELEASE_IMAGE=" + release.String(),
		"--tag", work.String(),
		filepath.Join(root, "e2e"),
	}
}

func buildImage(root string, args []string) error {
	output, err := runImageCommand(imageBuildTimeout, root, "podman", args...)
	if err != nil {
		return fmt.Errorf("build image: %v\n%s", err, output)
	}
	return nil
}

func loadImage(c cluster, image imageReference) error {
	if c.kindName == "" {
		return fmt.Errorf("load image %s: cluster %q is not a kind cluster", image, c.context)
	}
	output, err := runImageCommand(imageLoadTimeout, "", "kind", "load", "docker-image", image.String(), "--name", c.kindName)
	if err != nil {
		return fmt.Errorf("load image %s into kind cluster %q: %v\n%s", image, c.kindName, err, output)
	}
	return nil
}

func runImageCommand(timeout time.Duration, dir, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	return command.CombinedOutput()
}
