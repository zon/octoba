//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestResolveImageEnvironment(t *testing.T) {
	t.Run("builds defaults", func(t *testing.T) {
		clearImageEnvironment(t)
		release, work, releasePrebuilt, workPrebuilt := resolveImageEnvironment()

		if release.repository != defaultReleaseImageRepository {
			t.Errorf("release repository = %q, want %q", release.repository, defaultReleaseImageRepository)
		}
		if release.tag == "" {
			t.Error("release tag is empty")
		}
		if releasePrebuilt {
			t.Error("release image is prebuilt, want a build")
		}
		if work.repository != release.repository+"-work" {
			t.Errorf("work repository = %q, want %q", work.repository, release.repository+"-work")
		}
		if work.tag != release.tag {
			t.Errorf("work tag = %q, want %q", work.tag, release.tag)
		}
		if workPrebuilt {
			t.Error("work image is prebuilt, want a build")
		}
	})

	t.Run("uses a prebuilt image", func(t *testing.T) {
		clearImageEnvironment(t)
		t.Setenv("OCTOBA_E2E_IMAGE_REPOSITORY", "registry.example/octoba")
		t.Setenv("OCTOBA_E2E_IMAGE_TAG", "1.2.3")

		release, work, releasePrebuilt, workPrebuilt := resolveImageEnvironment()

		if release.String() != "registry.example/octoba:1.2.3" {
			t.Errorf("release image = %q, want registry.example/octoba:1.2.3", release)
		}
		if !releasePrebuilt {
			t.Error("release image is not prebuilt")
		}
		if work.String() != "registry.example/octoba-work:1.2.3" {
			t.Errorf("work image = %q, want registry.example/octoba-work:1.2.3", work)
		}
		if workPrebuilt {
			t.Error("work image is prebuilt, want a build")
		}
	})

	t.Run("uses a prebuilt work image", func(t *testing.T) {
		clearImageEnvironment(t)
		t.Setenv("OCTOBA_E2E_WORK_IMAGE_REPOSITORY", "registry.example/work")
		t.Setenv("OCTOBA_E2E_WORK_IMAGE_TAG", "work-tag")

		_, work, _, workPrebuilt := resolveImageEnvironment()

		if work.String() != "registry.example/work:work-tag" {
			t.Errorf("work image = %q, want registry.example/work:work-tag", work)
		}
		if !workPrebuilt {
			t.Error("work image is not prebuilt")
		}
	})
}

func TestImageBuildArgs(t *testing.T) {
	release := imageReference{repository: "registry.example/octoba", tag: "1.2.3"}
	work := imageReference{repository: "registry.example/octoba-work", tag: "1.2.3"}
	root := "/repo"

	releaseArgs := strings.Join(releaseBuildArgs(root, release), " ")
	for _, want := range []string{"--file /repo/Containerfile", "--tag " + release.String()} {
		if !strings.Contains(releaseArgs, want) {
			t.Errorf("release build args %q do not contain %q", releaseArgs, want)
		}
	}

	workArgs := strings.Join(workBuildArgs(root, release, work), " ")
	for _, want := range []string{
		"--file /repo/e2e/Containerfile.work",
		"--build-arg RELEASE_IMAGE=" + release.String(),
		"--tag " + work.String(),
	} {
		if !strings.Contains(workArgs, want) {
			t.Errorf("work build args %q do not contain %q", workArgs, want)
		}
	}
}

func TestWorkImageHasCloneTools(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("find repository root: %v", err)
	}
	path := filepath.Join(root, "e2e", workContainerfile)
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read work image Containerfile: %v", err)
	}

	packages := apkPackages(string(contents))
	for _, want := range []string{"git", "github-cli"} {
		if !packages[want] {
			t.Errorf("work image Containerfile %s does not install %q", path, want)
		}
	}
}

func TestWorkImageHasOpenCode(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("find repository root: %v", err)
	}
	path := filepath.Join(root, "e2e", workContainerfile)
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read work image Containerfile: %v", err)
	}

	text := string(contents)
	if !strings.Contains(text, "https://opencode.ai/v2/install") {
		t.Errorf("work image Containerfile %s does not install opencode", path)
	}
	if !regexp.MustCompile(`OPENCODE_VERSION=\d+\.\d+\.\d+`).MatchString(text) {
		t.Errorf("work image Containerfile %s does not pin the opencode version", path)
	}
	if !strings.Contains(text, "/root/.opencode/bin") {
		t.Errorf("work image Containerfile %s does not add opencode to PATH", path)
	}
	if packages := apkPackages(text); !packages["libstdc++"] {
		t.Errorf("work image Containerfile %s does not install libstdc++ needed by opencode", path)
	}
}

func apkPackages(containerfile string) map[string]bool {
	packages := map[string]bool{}
	for _, line := range strings.Split(containerfile, "\n") {
		fields := strings.Fields(line)
		for index := 0; index+1 < len(fields); index++ {
			if fields[index] != "apk" || fields[index+1] != "add" {
				continue
			}
			for _, field := range fields[index+2:] {
				if !strings.HasPrefix(field, "-") {
					packages[field] = true
				}
			}
		}
	}
	return packages
}

func TestKindClusterName(t *testing.T) {
	if got := kindClusterName("kind-octoba-e2e"); got != "octoba-e2e" {
		t.Errorf("kindClusterName = %q, want octoba-e2e", got)
	}
	if got := kindClusterName("remote"); got != "" {
		t.Errorf("kindClusterName for remote context = %q, want empty", got)
	}
}

func clearImageEnvironment(t *testing.T) {
	t.Helper()

	for _, name := range []string{
		"OCTOBA_E2E_IMAGE_REPOSITORY",
		"OCTOBA_E2E_IMAGE_TAG",
		"OCTOBA_E2E_WORK_IMAGE_REPOSITORY",
		"OCTOBA_E2E_WORK_IMAGE_TAG",
	} {
		t.Setenv(name, "")
	}
}
