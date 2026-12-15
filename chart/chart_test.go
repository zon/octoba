package chart_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"helm.sh/helm/v4/pkg/chart/common"
	chartutil "helm.sh/helm/v4/pkg/chart/common/util"
	"helm.sh/helm/v4/pkg/chart/loader"
	"helm.sh/helm/v4/pkg/engine"
)

const (
	releaseName      = "octoba"
	releaseNamespace = "octoba"
)

func TestRenderSharedResources(t *testing.T) {
	resources := render(t, baseValues("shop", "billing"))

	configMap := configMap(t, resources, releaseNamespace, "cluster")
	var cluster struct {
		RepoNamespaces []string `yaml:"repoNamespaces"`
		NATS           struct {
			URL    string `yaml:"url"`
			Secret string `yaml:"secret"`
			Auth   string `yaml:"auth"`
			TLS    bool   `yaml:"tls"`
			Stream string `yaml:"stream"`
		} `yaml:"nats"`
		Limits struct {
			NATSPayload      string `yaml:"natsPayload"`
			DispatchAttempts int    `yaml:"dispatchAttempts"`
			DispatchTimeout  string `yaml:"dispatchTimeout"`
			WorkflowTTL      string `yaml:"workflowTTL"`
		} `yaml:"limits"`
	}
	if err := yaml.Unmarshal([]byte(configMap.Data["cluster.yaml"]), &cluster); err != nil {
		t.Fatalf("decode cluster.yaml: %v", err)
	}
	if !reflect.DeepEqual(cluster.RepoNamespaces, []string{"shop", "billing"}) {
		t.Errorf("repoNamespaces = %v, want [shop billing]", cluster.RepoNamespaces)
	}
	if cluster.NATS.URL != "nats://nats.octoba.svc:4222" {
		t.Errorf("nats.url = %q", cluster.NATS.URL)
	}
	if cluster.NATS.Secret != "nats" {
		t.Errorf("nats.secret = %q, want nats", cluster.NATS.Secret)
	}
	if cluster.NATS.Auth != "basic" {
		t.Errorf("nats.auth = %q, want basic", cluster.NATS.Auth)
	}
	if cluster.NATS.TLS {
		t.Error("nats.tls = true, want false")
	}
	if cluster.NATS.Stream != "octoba" {
		t.Errorf("nats.stream = %q, want octoba", cluster.NATS.Stream)
	}
	if cluster.Limits.NATSPayload != "1M" {
		t.Errorf("limits.natsPayload = %q, want 1M", cluster.Limits.NATSPayload)
	}
	if cluster.Limits.DispatchAttempts != 5 {
		t.Errorf("limits.dispatchAttempts = %d, want 5", cluster.Limits.DispatchAttempts)
	}
	if cluster.Limits.DispatchTimeout != "1h" {
		t.Errorf("limits.dispatchTimeout = %q, want 1h", cluster.Limits.DispatchTimeout)
	}
	if cluster.Limits.WorkflowTTL != "168h" {
		t.Errorf("limits.workflowTTL = %q, want 168h", cluster.Limits.WorkflowTTL)
	}

	workflowRole := clusterRole(t, resources, "workflow")
	if !hasPolicyRule(workflowRole.Rules, "argoproj.io", "workflowtaskresults", []string{"create", "patch"}) {
		t.Errorf("workflow ClusterRole rules = %+v", workflowRole.Rules)
	}

	assertNoDispatcherResources(t, resources)
	assertNoWebhookResources(t, resources)
	assertChartLabels(t, resources)
}

func TestChartVersionIsPatchBump(t *testing.T) {
	data, err := os.ReadFile("Chart.yaml")
	if err != nil {
		t.Fatalf("read Chart.yaml: %v", err)
	}
	var metadata struct {
		Version string `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &metadata); err != nil {
		t.Fatalf("decode Chart.yaml: %v", err)
	}
	if got := metadata.Version; got != "0.1.1" {
		t.Errorf("chart version = %q, want 0.1.1", got)
	}
}

func TestRenderControllerResources(t *testing.T) {
	resources := render(t, baseValues("shop", "billing", "shop"))

	deployment := deployment(t, resources, releaseNamespace, "controller")
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 {
		t.Errorf("controller replicas = %v, want 1", deployment.Spec.Replicas)
	}
	if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		t.Errorf("controller strategy = %q, want Recreate", deployment.Spec.Strategy.Type)
	}
	if deployment.Spec.Template.Spec.ServiceAccountName != "controller" {
		t.Errorf("serviceAccountName = %q, want controller", deployment.Spec.Template.Spec.ServiceAccountName)
	}
	container := deployment.Spec.Template.Spec.Containers[0]
	if got := container.Image; got != "ghcr.io/zon/octoba:1.2.3" {
		t.Errorf("image = %q, want ghcr.io/zon/octoba:1.2.3", got)
	}
	if len(container.Command) != 2 || container.Command[0] != "octoba" || container.Command[1] != "controller" {
		t.Errorf("command = %v, want [octoba controller]", container.Command)
	}
	wantEnv := map[string]string{
		"NATS_URL":          "nats://nats.octoba.svc:4222",
		"NATS_SECRET":       "nats",
		"NATS_AUTH":         "basic",
		"NATS_TLS":          "false",
		"NATS_STREAM":       "octoba",
		"NATS_MAX_PAYLOAD":  "1M",
		"DISPATCH_ATTEMPTS": "5",
		"DISPATCH_TIMEOUT":  "1h",
		"WORKFLOW_TTL":      "168h",
	}
	if got := envMap(container.Env); !equalStringMap(got, wantEnv) {
		t.Errorf("environment = %v, want %v", got, wantEnv)
	}
	if !hasVolumeMount(container.VolumeMounts, "nats", "/etc/octoba/nats") {
		t.Errorf("missing NATS Secret mount: %v", container.VolumeMounts)
	}
	if !hasVolume(deployment.Spec.Template.Spec.Volumes, "nats", "nats") {
		t.Errorf("missing NATS Secret volume: %v", deployment.Spec.Template.Spec.Volumes)
	}

	serviceAccount := serviceAccount(t, resources, releaseNamespace, "controller")
	if serviceAccount.Name != "controller" {
		t.Errorf("service account = %q, want controller", serviceAccount.Name)
	}

	binding := roleBinding(t, resources, releaseNamespace, "controller")
	if binding.RoleRef.Name != "controller" || binding.RoleRef.Kind != "ClusterRole" {
		t.Errorf("roleRef = %+v, want controller ClusterRole", binding.RoleRef)
	}
	if len(binding.Subjects) != 1 || binding.Subjects[0].Name != "controller" || binding.Subjects[0].Namespace != releaseNamespace {
		t.Errorf("subjects = %+v, want controller in %s", binding.Subjects, releaseNamespace)
	}

	configsRole := clusterRole(t, resources, "controller-configs")
	wantConfigsRules := []rbacv1.PolicyRule{
		{
			APIGroups: []string{"octoba.io"},
			Resources: []string{"octobaconfigs"},
			Verbs:     []string{"get", "list", "watch", "update"},
		},
		{
			APIGroups: []string{"octoba.io"},
			Resources: []string{"octobaconfigs/status"},
			Verbs:     []string{"get", "update", "patch"},
		},
		{
			APIGroups:     []string{"apiextensions.k8s.io"},
			Resources:     []string{"customresourcedefinitions"},
			ResourceNames: []string{"cronworkflows.argoproj.io"},
			Verbs:         []string{"get"},
		},
	}
	if !reflect.DeepEqual(configsRole.Rules, wantConfigsRules) {
		t.Errorf("controller-configs ClusterRole rules = %+v, want %+v", configsRole.Rules, wantConfigsRules)
	}

	configsBinding := clusterRoleBinding(t, resources, "controller-configs")
	if configsBinding.RoleRef.Name != "controller-configs" || configsBinding.RoleRef.Kind != "ClusterRole" || configsBinding.RoleRef.APIGroup != rbacv1.GroupName {
		t.Errorf("controller-configs roleRef = %+v", configsBinding.RoleRef)
	}
	if len(configsBinding.Subjects) != 1 || configsBinding.Subjects[0].Kind != rbacv1.ServiceAccountKind || configsBinding.Subjects[0].Name != "controller" || configsBinding.Subjects[0].Namespace != releaseNamespace {
		t.Errorf("controller-configs subjects = %+v, want controller in %s", configsBinding.Subjects, releaseNamespace)
	}

	controllerRole := clusterRole(t, resources, "controller")
	for _, rule := range []struct {
		apiGroup string
		resource string
		verbs    []string
	}{
		{"argoproj.io", "workflowtemplates", []string{"create", "get", "update", "delete"}},
		{"argoproj.io", "workflows", []string{"create", "get"}},
		{"argoproj.io", "cronworkflows", []string{"create", "get", "list", "update", "delete"}},
		{"", "configmaps", []string{"get", "list", "watch", "create", "update", "delete"}},
		{"rbac.authorization.k8s.io", "rolebindings", []string{"get", "list", "watch"}},
		{"", "secrets", []string{"get", "list", "watch", "create", "update", "delete"}},
		{"coordination.k8s.io", "leases", []string{"get", "create", "update", "delete"}},
	} {
		if !hasPolicyRule(controllerRole.Rules, rule.apiGroup, rule.resource, rule.verbs) {
			t.Errorf("controller ClusterRole missing %s %s %v: %+v", rule.apiGroup, rule.resource, rule.verbs, controllerRole.Rules)
		}
	}
	for _, rule := range controllerRole.Rules {
		if contains(rule.APIGroups, "octoba.io") {
			t.Errorf("controller ClusterRole still grants octoba.io access: %+v", rule)
		}
	}

	for _, namespace := range []string{"shop", "billing"} {
		binding := roleBinding(t, resources, namespace, "controller")
		if binding.RoleRef.Name != "controller" || binding.RoleRef.Kind != "ClusterRole" || binding.RoleRef.APIGroup != rbacv1.GroupName {
			t.Errorf("%s controller roleRef = %+v", namespace, binding.RoleRef)
		}
		if len(binding.Subjects) != 1 || binding.Subjects[0].Kind != rbacv1.ServiceAccountKind || binding.Subjects[0].Name != "controller" || binding.Subjects[0].Namespace != releaseNamespace {
			t.Errorf("%s controller subjects = %+v, want controller in %s", namespace, binding.Subjects, releaseNamespace)
		}
	}
	if got := count(resources, "RoleBinding", "controller"); got != 3 {
		t.Errorf("controller RoleBindings = %d, want 3 (release and two unique repo namespaces)", got)
	}
	assertNoDispatcherResources(t, resources)
}

func TestRenderRepoResources(t *testing.T) {
	resources := render(t, baseValues("shop", "billing", "shop"))

	for _, namespace := range []string{"shop", "billing"} {
		workflow := roleBinding(t, resources, namespace, "workflow")
		if workflow.RoleRef.Name != "workflow" || workflow.RoleRef.Kind != "ClusterRole" || workflow.RoleRef.APIGroup != rbacv1.GroupName {
			t.Errorf("%s workflow roleRef = %+v", namespace, workflow.RoleRef)
		}
		if len(workflow.Subjects) != 1 || workflow.Subjects[0].Kind != rbacv1.ServiceAccountKind || workflow.Subjects[0].Name != "default" || workflow.Subjects[0].Namespace != namespace {
			t.Errorf("%s workflow subjects = %+v, want default in %s", namespace, workflow.Subjects, namespace)
		}
	}

	if got := count(resources, "RoleBinding", "dispatcher"); got != 0 {
		t.Errorf("dispatcher RoleBindings = %d, want 0", got)
	}
	if got := count(resources, "RoleBinding", "workflow"); got != 2 {
		t.Errorf("workflow RoleBindings = %d, want 2", got)
	}
	if got := count(resources, "Secret", "octoba-nats"); got != 0 {
		t.Errorf("octoba-nats Secrets without source = %d, want 0", got)
	}
}

func TestRenderCopiesNATSSecretToEveryRepoNamespace(t *testing.T) {
	values := baseValues("shop", "billing", "shop")
	values["nats"].(map[string]any)["secret"] = "cluster-nats"
	sourceData := map[string]any{
		"username": "b2N0b2Jh",
		"password": "cGFzcw==",
	}

	provider := newFakeProvider(
		namespaceObject("default"),
		namespaceObject(releaseNamespace),
		namespaceObject("shop"),
		namespaceObject("billing"),
		natsSecretObject(releaseNamespace, "cluster-nats", sourceData),
	)
	resources, err := renderWithProvider(values, provider)
	if err != nil {
		t.Fatalf("render chart: %v", err)
	}

	wantData := map[string]string{
		"username": "octoba",
		"password": "pass",
	}
	for _, namespace := range []string{"shop", "billing"} {
		copy := secret(t, resources, namespace, "octoba-nats")
		if copy.Type != corev1.SecretTypeOpaque {
			t.Errorf("%s secret type = %q, want Opaque", namespace, copy.Type)
		}
		if got := secretStringData(copy); !equalStringMap(got, wantData) {
			t.Errorf("%s secret data = %v, want %v", namespace, got, wantData)
		}
	}

	if got := count(resources, "Secret", "octoba-nats"); got != 2 {
		t.Errorf("octoba-nats Secrets = %d, want 2 for two unique namespaces", got)
	}
	assertChartLabels(t, resources)
}

func TestRenderCopiedNATSSecretIsOpaque(t *testing.T) {
	values := baseValues("shop")
	source := natsSecretObject(releaseNamespace, "nats", map[string]any{"username": "b2N0b2Jh"})
	source.Object["type"] = "kubernetes.io/basic-auth"
	provider := newFakeProvider(
		namespaceObject("default"),
		namespaceObject(releaseNamespace),
		namespaceObject("shop"),
		source,
	)

	resources, err := renderWithProvider(values, provider)
	if err != nil {
		t.Fatalf("render chart: %v", err)
	}
	if got := secret(t, resources, "shop", "octoba-nats").Type; got != corev1.SecretTypeOpaque {
		t.Errorf("copied secret type = %q, want Opaque", got)
	}
}

func TestRenderSkipsNATSSecretCopiesWithoutSource(t *testing.T) {
	resources := render(t, baseValues("shop"))
	if got := count(resources, "Secret", "octoba-nats"); got != 0 {
		t.Errorf("octoba-nats Secrets without source = %d, want 0", got)
	}
}

func TestRenderRequiresNATSSecret(t *testing.T) {
	provider := newFakeProvider(
		namespaceObject("default"),
		namespaceObject(releaseNamespace),
		namespaceObject("shop"),
	)

	_, err := renderWithProvider(baseValues("shop"), provider)
	if err == nil {
		t.Fatal("render succeeded with a missing NATS secret")
	}
	if !strings.Contains(err.Error(), "nats.secret") {
		t.Errorf("error = %v, want it to name nats.secret", err)
	}
	if !strings.Contains(err.Error(), "nats") {
		t.Errorf("error = %v, want it to name the missing secret", err)
	}
}

func TestRenderRefreshesNATSSecretCopies(t *testing.T) {
	values := baseValues("shop")
	provider := func(username string) fakeProvider {
		return newFakeProvider(
			namespaceObject("default"),
			namespaceObject(releaseNamespace),
			namespaceObject("shop"),
			natsSecretObject(releaseNamespace, "nats", map[string]any{"username": username}),
		)
	}

	resources, err := renderWithProvider(values, provider("b2xk"))
	if err != nil {
		t.Fatalf("render chart: %v", err)
	}
	if got := string(secret(t, resources, "shop", "octoba-nats").Data["username"]); got != "old" {
		t.Errorf("initial copied username = %q, want old", got)
	}

	resources, err = renderWithProvider(values, provider("bmV3"))
	if err != nil {
		t.Fatalf("render upgraded chart: %v", err)
	}
	if got := string(secret(t, resources, "shop", "octoba-nats").Data["username"]); got != "new" {
		t.Errorf("upgraded copied username = %q, want new", got)
	}
}

func TestRenderWebhooks(t *testing.T) {
	values := baseValues("shop")
	values["certManager"] = map[string]any{
		"enabled": true,
		"issuerRef": map[string]any{
			"name":  "letsencrypt-prod",
			"kind":  "ClusterIssuer",
			"group": "cert-manager.io",
		},
	}
	values["webhooks"] = map[string]any{
		"enabled": true,
		"tls": map[string]any{
			"secret":   "octoba-webhooks-tls",
			"dnsNames": []any{"webhooks.example.com"},
		},
		"repos": []any{
			map[string]any{
				"uri":    "github.com/zon/octoba",
				"events": []any{"push", "issues"},
				"secret": "octoba-webhooks",
			},
			map[string]any{
				"uri":    "github.com/zon/billing",
				"secret": "octoba-webhooks",
			},
		},
	}

	resources := render(t, values, "cert-manager.io/v1")

	configMap := configMap(t, resources, releaseNamespace, "webhooks")
	assertWebhookLabels(t, configMap.Labels, false)
	var webhookConfig struct {
		TLS struct {
			Secret string `yaml:"secret"`
		} `yaml:"tls"`
		Repos []struct {
			URI    string   `yaml:"uri"`
			Events []string `yaml:"events"`
			Secret string   `yaml:"secret"`
		} `yaml:"repos"`
	}
	if err := yaml.Unmarshal([]byte(configMap.Data["webhooks.yaml"]), &webhookConfig); err != nil {
		t.Fatalf("decode webhooks.yaml: %v\n%s", err, configMap.Data["webhooks.yaml"])
	}
	if webhookConfig.TLS.Secret != "octoba-webhooks-tls" {
		t.Errorf("tls.secret = %q", webhookConfig.TLS.Secret)
	}
	if len(webhookConfig.Repos) != 2 {
		t.Fatalf("repos = %d, want 2", len(webhookConfig.Repos))
	}
	if webhookConfig.Repos[0].URI != "github.com/zon/octoba" || webhookConfig.Repos[0].Secret != "octoba-webhooks" {
		t.Errorf("repos[0] = %+v", webhookConfig.Repos[0])
	}
	if len(webhookConfig.Repos[0].Events) != 2 || webhookConfig.Repos[0].Events[0] != "push" {
		t.Errorf("repos[0].events = %v", webhookConfig.Repos[0].Events)
	}
	if len(webhookConfig.Repos[1].Events) != 0 {
		t.Errorf("repos[1].events = %v, want empty", webhookConfig.Repos[1].Events)
	}

	controllerDeployment := deployment(t, resources, releaseNamespace, "controller")
	deployment := deployment(t, resources, releaseNamespace, "webhooks")
	assertWebhookLabels(t, deployment.Labels, true)
	assertWebhookLabels(t, deployment.Spec.Selector.MatchLabels, true)
	assertWebhookLabels(t, deployment.Spec.Template.Labels, true)
	if deployment.Spec.Selector.MatchLabels["app.kubernetes.io/component"] == controllerDeployment.Spec.Selector.MatchLabels["app.kubernetes.io/component"] {
		t.Errorf("webhooks and controller selectors both use component %q", deployment.Spec.Selector.MatchLabels["app.kubernetes.io/component"])
	}
	container := deployment.Spec.Template.Spec.Containers[0]
	if got := container.Image; got != "ghcr.io/zon/octoba:1.2.3" {
		t.Errorf("image = %q", got)
	}
	if len(container.Command) != 2 || container.Command[0] != "octoba" || container.Command[1] != "gateway" {
		t.Errorf("command = %v, want [octoba gateway]", container.Command)
	}
	if len(container.Ports) != 1 || container.Ports[0].ContainerPort != 8443 {
		t.Errorf("ports = %+v, want 8443", container.Ports)
	}
	if container.ReadinessProbe == nil || container.ReadinessProbe.HTTPGet == nil {
		t.Fatalf("readiness probe = %+v, want an HTTP GET", container.ReadinessProbe)
	}
	if got := container.ReadinessProbe.HTTPGet.Path; got != "/readyz" {
		t.Errorf("readiness probe path = %q, want /readyz", got)
	}
	if got := container.ReadinessProbe.HTTPGet.Port.IntValue(); got != 8081 {
		t.Errorf("readiness probe port = %d, want 8081", got)
	}
	if container.ReadinessProbe.TCPSocket != nil {
		t.Errorf("readiness probe = %+v, want no TCP socket", container.ReadinessProbe)
	}
	wantEnv := map[string]string{
		"NATS_URL":         "nats://nats.octoba.svc:4222",
		"NATS_AUTH":        "basic",
		"NATS_TLS":         "false",
		"NATS_STREAM":      "octoba",
		"NATS_MAX_PAYLOAD": "1M",
	}
	if got := envMap(container.Env); !equalStringMap(got, wantEnv) {
		t.Errorf("environment = %v, want %v", got, wantEnv)
	}
	if !hasVolumeMount(container.VolumeMounts, "config", "/etc/octoba") {
		t.Errorf("missing config mount: %v", container.VolumeMounts)
	}
	if !hasVolumeMount(container.VolumeMounts, "nats", "/etc/octoba/nats") {
		t.Errorf("missing NATS mount: %v", container.VolumeMounts)
	}
	if !hasVolumeMount(container.VolumeMounts, "tls", "/etc/octoba/tls") {
		t.Errorf("missing TLS mount: %v", container.VolumeMounts)
	}
	if !hasVolumeMount(container.VolumeMounts, "repo-0", "/etc/octoba/repos/octoba-webhooks") {
		t.Errorf("missing repo Secret mount: %v", container.VolumeMounts)
	}
	if got := len(container.VolumeMounts); got != 4 {
		t.Errorf("volume mounts = %d, want 4 (one repo Secret)", got)
	}

	service := serviceFixture(t, resources, releaseNamespace, "webhooks")
	assertWebhookLabels(t, service.Labels, true)
	assertWebhookLabels(t, service.Spec.Selector, true)
	if service.Spec.Type != corev1.ServiceTypeClusterIP {
		t.Errorf("service type = %q", service.Spec.Type)
	}
	if len(service.Spec.Ports) != 1 || service.Spec.Ports[0].Port != 443 || service.Spec.Ports[0].TargetPort.IntVal != 8443 {
		t.Errorf("service ports = %+v", service.Spec.Ports)
	}

	certificate := find(t, resources, "Certificate", releaseNamespace, "octoba-webhooks-tls")
	if got := certificate.GetNamespace(); got != releaseNamespace {
		t.Errorf("certificate namespace = %q, want %s", got, releaseNamespace)
	}
	assertWebhookLabels(t, certificate.GetLabels(), true)
	if got := nestedString(t, certificate, "spec", "secretName"); got != "octoba-webhooks-tls" {
		t.Errorf("certificate secretName = %q", got)
	}
	if got := nestedString(t, certificate, "spec", "issuerRef", "name"); got != "letsencrypt-prod" {
		t.Errorf("certificate issuerRef.name = %q", got)
	}
	if got := nestedString(t, certificate, "spec", "issuerRef", "kind"); got != "ClusterIssuer" {
		t.Errorf("certificate issuerRef.kind = %q", got)
	}
	if got := nestedString(t, certificate, "spec", "issuerRef", "group"); got != "cert-manager.io" {
		t.Errorf("certificate issuerRef.group = %q", got)
	}
	dnsNames, _, _ := unstructured.NestedStringSlice(certificate.Object, "spec", "dnsNames")
	if len(dnsNames) != 1 || dnsNames[0] != "webhooks.example.com" {
		t.Errorf("certificate dnsNames = %v", dnsNames)
	}

	assertNoTLSSecret(t, resources)
	assertChartLabels(t, resources)
}

func TestRenderWebhookFilters(t *testing.T) {
	type filter struct {
		Path   string   `yaml:"path"`
		Values []string `yaml:"values"`
	}

	values := baseValues("shop")
	values["webhooks"] = map[string]any{
		"enabled": true,
		"tls": map[string]any{
			"secret":   "octoba-webhooks-tls",
			"dnsNames": []any{"webhooks.example.com"},
		},
		"repos": []any{
			map[string]any{
				"uri":    "github.com/zon/octoba",
				"secret": "octoba-webhooks",
				"filters": map[string]any{
					"require": []any{
						map[string]any{"path": "ref", "values": []any{"refs/heads/main"}},
						map[string]any{"path": "pull_request.base.ref", "values": []any{"main", "release"}},
					},
					"reject": []any{
						map[string]any{"path": "sender.login", "values": []any{"dependabot[bot]", "renovate[bot]"}},
					},
				},
			},
			map[string]any{
				"uri":    "github.com/zon/billing",
				"secret": "octoba-webhooks",
				"filters": map[string]any{
					"require": []any{},
					"reject":  []any{},
				},
			},
		},
	}

	resources := render(t, values)

	configMap := configMap(t, resources, releaseNamespace, "webhooks")
	var webhookConfig struct {
		Repos []struct {
			Filters struct {
				Require []filter `yaml:"require"`
				Reject  []filter `yaml:"reject"`
			} `yaml:"filters"`
		} `yaml:"repos"`
	}
	if err := yaml.Unmarshal([]byte(configMap.Data["webhooks.yaml"]), &webhookConfig); err != nil {
		t.Fatalf("decode webhooks.yaml: %v\n%s", err, configMap.Data["webhooks.yaml"])
	}
	if len(webhookConfig.Repos) != 2 {
		t.Fatalf("repos = %d, want 2", len(webhookConfig.Repos))
	}

	wantRequire := []filter{
		{Path: "ref", Values: []string{"refs/heads/main"}},
		{Path: "pull_request.base.ref", Values: []string{"main", "release"}},
	}
	if got := webhookConfig.Repos[0].Filters.Require; !reflect.DeepEqual(got, wantRequire) {
		t.Errorf("repos[0].filters.require = %#v, want %#v", got, wantRequire)
	}
	wantReject := []filter{
		{Path: "sender.login", Values: []string{"dependabot[bot]", "renovate[bot]"}},
	}
	if got := webhookConfig.Repos[0].Filters.Reject; !reflect.DeepEqual(got, wantReject) {
		t.Errorf("repos[0].filters.reject = %#v, want %#v", got, wantReject)
	}
	if got := webhookConfig.Repos[1].Filters; len(got.Require) != 0 || len(got.Reject) != 0 {
		t.Errorf("repos[1].filters = %#v, want empty", got)
	}
}

func TestCertificateAutoOnlyWithAPIPresent(t *testing.T) {
	values := baseValues("shop")
	values["webhooks"] = map[string]any{
		"enabled": true,
		"tls": map[string]any{
			"secret":   "octoba-webhooks-tls",
			"dnsNames": []any{"webhooks.example.com"},
		},
		"repos": []any{map[string]any{"uri": "github.com/zon/octoba", "secret": "octoba-webhooks"}},
	}

	resources := render(t, values)
	if hasKind(resources, "Certificate") {
		t.Error("auto created a Certificate without the cert-manager API")
	}

	resources = render(t, values, "cert-manager.io/v1")
	if !hasKind(resources, "Certificate") {
		t.Error("auto did not create a Certificate with the cert-manager API present")
	}

	values["certManager"] = map[string]any{"enabled": false}
	resources = render(t, values, "cert-manager.io/v1")
	if hasKind(resources, "Certificate") {
		t.Error("certManager.enabled false created a Certificate")
	}

	values["certManager"] = map[string]any{
		"enabled":   true,
		"issuerRef": map[string]any{"name": "letsencrypt-prod"},
	}
	if _, err := renderError(values); err == nil || !strings.Contains(err.Error(), "cert-manager") {
		t.Errorf("true without the cert-manager API: error = %v, want it to name cert-manager", err)
	}
	resources = render(t, values, "cert-manager.io/v1")
	if !hasKind(resources, "Certificate") {
		t.Error("true did not create a Certificate with the cert-manager API present")
	}

	resources = render(t, baseValues("shop"), "cert-manager.io/v1")
	if hasKind(resources, "Certificate") {
		t.Error("auto created a Certificate with webhooks disabled")
	}
}

func TestCertificateRequiresDNSNames(t *testing.T) {
	values := baseValues("shop")
	values["webhooks"] = map[string]any{
		"enabled": true,
		"tls": map[string]any{
			"secret":   "octoba-webhooks-tls",
			"dnsNames": []any{},
		},
		"repos": []any{map[string]any{"uri": "github.com/zon/octoba", "secret": "octoba-webhooks"}},
	}

	if _, err := renderError(values, "cert-manager.io/v1"); err == nil || !strings.Contains(err.Error(), "webhooks.tls.dnsNames") {
		t.Errorf("empty dnsNames with the cert-manager API: error = %v, want it to name webhooks.tls.dnsNames", err)
	}

	values["certManager"] = map[string]any{"enabled": false}
	resources := render(t, values, "cert-manager.io/v1")
	if hasKind(resources, "Certificate") {
		t.Error("certManager.enabled false created a Certificate with empty dnsNames")
	}
}

func TestRenderRejectsMissingValues(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(map[string]any)
		apiVersions []string
		want        string
	}{
		{
			name:   "missing URL",
			mutate: func(values map[string]any) { values["nats"].(map[string]any)["url"] = "" },
			want:   "nats.url",
		},
		{
			name:   "missing stream",
			mutate: func(values map[string]any) { values["nats"].(map[string]any)["stream"] = "" },
			want:   "nats.stream",
		},
		{
			name:   "missing payload",
			mutate: func(values map[string]any) { values["limits"].(map[string]any)["natsPayload"] = "" },
			want:   "limits.natsPayload",
		},
		{
			name:   "missing image repository",
			mutate: func(values map[string]any) { values["image"].(map[string]any)["repository"] = "" },
			want:   "image.repository",
		},
		{
			name:   "missing image tag",
			mutate: func(values map[string]any) { values["image"].(map[string]any)["tag"] = "" },
			want:   "image.tag",
		},
		{
			name:   "invalid auth",
			mutate: func(values map[string]any) { values["nats"].(map[string]any)["auth"] = "password" },
			want:   "nats.auth",
		},
		{
			name:   "invalid payload",
			mutate: func(values map[string]any) { values["limits"].(map[string]any)["natsPayload"] = "large" },
			want:   "limits.natsPayload",
		},
		{
			name:   "invalid attempts",
			mutate: func(values map[string]any) { values["limits"].(map[string]any)["dispatchAttempts"] = 0 },
			want:   "limits.dispatchAttempts",
		},
		{
			name:   "invalid timeout",
			mutate: func(values map[string]any) { values["limits"].(map[string]any)["dispatchTimeout"] = "1 day" },
			want:   "limits.dispatchTimeout",
		},
		{
			name:   "invalid TTL",
			mutate: func(values map[string]any) { values["limits"].(map[string]any)["workflowTTL"] = "168" },
			want:   "limits.workflowTTL",
		},
		{
			name:   "invalid cert-manager setting",
			mutate: func(values map[string]any) { values["certManager"].(map[string]any)["enabled"] = "sometimes" },
			want:   "certManager.enabled",
		},
		{
			name: "missing repo namespace",
			mutate: func(values map[string]any) {
				values["repoNamespaces"] = []any{"shop", ""}
			},
			want: "repoNamespaces",
		},
		{
			name: "repo namespaces not a list",
			mutate: func(values map[string]any) {
				values["repoNamespaces"] = "shop"
			},
			want: "repoNamespaces",
		},
		{
			name: "missing webhook TLS secret",
			mutate: enableWebhooks(func(values map[string]any) {
				values["webhooks"].(map[string]any)["tls"].(map[string]any)["secret"] = ""
			}),
			want: "webhooks.tls.secret",
		},
		{
			name: "missing certificate issuer name",
			mutate: enableWebhooks(func(values map[string]any) {
				values["certManager"].(map[string]any)["enabled"] = true
				values["certManager"].(map[string]any)["issuerRef"].(map[string]any)["name"] = ""
			}),
			apiVersions: []string{"cert-manager.io/v1"},
			want:        "certManager.issuerRef.name",
		},
		{
			name: "missing webhook repo URI",
			mutate: enableWebhooks(func(values map[string]any) {
				values["webhooks"].(map[string]any)["repos"].([]any)[0].(map[string]any)["uri"] = ""
			}),
			want: "webhooks.repos[0].uri",
		},
		{
			name: "missing webhook repo secret",
			mutate: enableWebhooks(func(values map[string]any) {
				values["webhooks"].(map[string]any)["repos"].([]any)[0].(map[string]any)["secret"] = ""
			}),
			want: "webhooks.repos[0].secret",
		},
		{
			name: "duplicate normalized repo URI",
			mutate: enableWebhooks(func(values map[string]any) {
				values["webhooks"].(map[string]any)["repos"] = []any{
					map[string]any{"uri": "github.com/zon/octoba", "secret": "first"},
					map[string]any{"uri": "https://github.com/zon/octoba.git/", "secret": "second"},
				}
			}),
			want: "duplicate",
		},
		{
			name: "invalid webhook event",
			mutate: enableWebhooks(func(values map[string]any) {
				values["webhooks"].(map[string]any)["repos"] = []any{
					map[string]any{"uri": "github.com/zon/octoba", "secret": "webhook", "events": []any{"pull_request.opened"}},
				}
			}),
			want: "events",
		},
		{
			name: "webhook filters not an object",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = "ref"
			}),
			want: "webhooks.repos[0].filters",
		},
		{
			name: "webhook require not a list",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{"require": "ref"}
			}),
			want: "webhooks.repos[0].filters.require",
		},
		{
			name: "webhook reject not a list",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{"reject": "sender.login"}
			}),
			want: "webhooks.repos[0].filters.reject",
		},
		{
			name: "webhook filter entry not an object",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{
					"require": []any{"ref"},
				}
			}),
			want: "webhooks.repos[0].filters.require[0]",
		},
		{
			name: "webhook filter missing path",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{
					"require": []any{map[string]any{"values": []any{"refs/heads/main"}}},
				}
			}),
			want: "webhooks.repos[0].filters.require[0].path",
		},
		{
			name: "webhook filter empty path",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{
					"require": []any{map[string]any{"path": "", "values": []any{"refs/heads/main"}}},
				}
			}),
			want: "webhooks.repos[0].filters.require[0].path",
		},
		{
			name: "webhook filter empty path segment",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{
					"reject": []any{map[string]any{"path": "sender..login", "values": []any{"dependabot[bot]"}}},
				}
			}),
			want: "webhooks.repos[0].filters.reject[0].path",
		},
		{
			name: "webhook filter missing values",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{
					"require": []any{map[string]any{"path": "ref"}},
				}
			}),
			want: "webhooks.repos[0].filters.require[0].values",
		},
		{
			name: "webhook filter empty values",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{
					"require": []any{map[string]any{"path": "ref", "values": []any{}}},
				}
			}),
			want: "webhooks.repos[0].filters.require[0].values",
		},
		{
			name: "webhook filter empty value",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{
					"require": []any{map[string]any{"path": "ref", "values": []any{"refs/heads/main", ""}}},
				}
			}),
			want: "webhooks.repos[0].filters.require[0].values[1]",
		},
		{
			name: "webhook filter values not a list",
			mutate: enableWebhooks(func(values map[string]any) {
				webhookRepo(values)["filters"] = map[string]any{
					"require": []any{map[string]any{"path": "ref", "values": "refs/heads/main"}},
				}
			}),
			want: "webhooks.repos[0].filters.require[0].values",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values := baseValues("shop")
			tt.mutate(values)
			_, err := renderError(values, tt.apiVersions...)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestRenderWithoutRepoNamespaces(t *testing.T) {
	values := baseValues()
	resources := render(t, values)
	if got := count(resources, "RoleBinding", "controller"); got != 1 {
		t.Errorf("controller RoleBindings = %d, want 1", got)
	}
	assertNoDispatcherResources(t, resources)
	if hasKind(resources, "Namespace") {
		t.Error("chart rendered a Namespace")
	}
}

func TestRenderRequiresExistingNamespaces(t *testing.T) {
	values := baseValues("shop")

	provider := newFakeProvider(
		namespaceObject("default"),
		namespaceObject("octoba"),
		namespaceObject("shop"),
		natsSecretObject("octoba", "nats", map[string]any{
			"username": "b2N0b2Jh",
			"password": "cGFzcw==",
		}),
	)
	resources, err := renderWithProvider(values, provider)
	if err != nil {
		t.Fatalf("render with existing namespaces: %v", err)
	}
	secret := secret(t, resources, "shop", "octoba-nats")
	if got := string(secret.Data["username"]); got != "octoba" {
		t.Errorf("copied username = %q, want octoba", got)
	}
	if got := string(secret.Data["password"]); got != "pass" {
		t.Errorf("copied password = %q, want pass", got)
	}

	values["repoNamespaces"] = []any{"shop", "billing"}
	_, err = renderWithProvider(values, provider)
	if err == nil {
		t.Fatal("render succeeded with a missing repo namespace")
	}
	if !strings.Contains(err.Error(), "billing") {
		t.Errorf("error = %v, want it to name billing", err)
	}

	_, err = renderWithProvider(baseValues("shop"), newFakeProvider(
		namespaceObject("default"),
		namespaceObject("shop"),
	))
	if err == nil {
		t.Fatal("render succeeded with the release namespace missing")
	}
	if !strings.Contains(err.Error(), releaseNamespace) {
		t.Errorf("error = %v, want it to name %s", err, releaseNamespace)
	}
}

func baseValues(namespaces ...string) map[string]any {
	repoNamespaces := make([]any, 0, len(namespaces))
	for _, namespace := range namespaces {
		repoNamespaces = append(repoNamespaces, namespace)
	}
	return map[string]any{
		"repoNamespaces": repoNamespaces,
		"nats": map[string]any{
			"url":    "nats://nats.octoba.svc:4222",
			"secret": "nats",
			"auth":   "basic",
			"tls":    false,
			"stream": "octoba",
		},
		"limits": map[string]any{
			"natsPayload": "1M",
		},
		"image": map[string]any{
			"repository": "ghcr.io/zon/octoba",
			"tag":        "1.2.3",
		},
		"certManager": map[string]any{
			"enabled": "auto",
			"issuerRef": map[string]any{
				"name":  "letsencrypt-prod",
				"kind":  "ClusterIssuer",
				"group": "cert-manager.io",
			},
		},
	}
}

func enableWebhooks(mutate func(map[string]any)) func(map[string]any) {
	return func(values map[string]any) {
		values["webhooks"] = map[string]any{
			"enabled": true,
			"tls": map[string]any{
				"secret":   "octoba-webhooks-tls",
				"dnsNames": []any{"webhooks.example.com"},
			},
			"repos": []any{
				map[string]any{"uri": "github.com/zon/octoba", "secret": "octoba-webhooks"},
			},
		}
		mutate(values)
	}
}

func webhookRepo(values map[string]any) map[string]any {
	return values["webhooks"].(map[string]any)["repos"].([]any)[0].(map[string]any)
}

func render(t *testing.T, values map[string]any, apiVersions ...string) map[string]*unstructured.Unstructured {
	t.Helper()
	resources, err := renderValues(values, apiVersions...)
	if err != nil {
		t.Fatalf("render chart: %v", err)
	}
	return resources
}

func renderError(values map[string]any, apiVersions ...string) (map[string]*unstructured.Unstructured, error) {
	return renderValues(values, apiVersions...)
}

func renderValues(values map[string]any, apiVersions ...string) (map[string]*unstructured.Unstructured, error) {
	return renderWithProvider(values, nil, apiVersions...)
}

func renderWithProvider(values map[string]any, provider engine.ClientProvider, apiVersions ...string) (map[string]*unstructured.Unstructured, error) {
	chart, err := loader.Load(".")
	if err != nil {
		return nil, fmt.Errorf("load chart: %w", err)
	}
	capabilities := common.DefaultCapabilities.Copy()
	for _, apiVersion := range apiVersions {
		capabilities.APIVersions = append(capabilities.APIVersions, apiVersion)
	}
	renderValues, err := chartutil.ToRenderValues(chart, values, common.ReleaseOptions{
		Name:      releaseName,
		Namespace: releaseNamespace,
		IsInstall: true,
	}, capabilities)
	if err != nil {
		return nil, fmt.Errorf("compose values: %w", err)
	}

	var rendered map[string]string
	if provider == nil {
		rendered, err = engine.Render(chart, renderValues)
	} else {
		rendered, err = engine.RenderWithClientProvider(chart, renderValues, provider)
	}
	if err != nil {
		return nil, err
	}

	files := make([]string, 0, len(rendered))
	for name := range rendered {
		files = append(files, name)
	}
	sort.Strings(files)

	resources := make(map[string]*unstructured.Unstructured)
	for _, name := range files {
		decoder := yamlutil.NewYAMLOrJSONDecoder(strings.NewReader(rendered[name]), 4096)
		for {
			var object unstructured.Unstructured
			if err := decoder.Decode(&object); err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return nil, fmt.Errorf("decode %s: %w", name, err)
			}
			if len(object.Object) == 0 {
				continue
			}
			resources[resourceKey(object.GetKind(), object.GetNamespace(), object.GetName())] = &object
		}
	}
	return resources, nil
}

func resourceKey(kind, namespace, name string) string {
	if namespace == "" {
		return kind + "/" + name
	}
	return kind + "/" + namespace + "/" + name
}

func find(t *testing.T, resources map[string]*unstructured.Unstructured, kind, namespace, name string) *unstructured.Unstructured {
	t.Helper()
	resource, ok := resources[resourceKey(kind, namespace, name)]
	if !ok {
		available := make([]string, 0, len(resources))
		for key := range resources {
			available = append(available, key)
		}
		sort.Strings(available)
		t.Fatalf("%s not found; have %v", resourceKey(kind, namespace, name), available)
	}
	return resource
}

func configMap(t *testing.T, resources map[string]*unstructured.Unstructured, namespace, name string) *corev1.ConfigMap {
	t.Helper()
	var value corev1.ConfigMap
	decode(t, find(t, resources, "ConfigMap", namespace, name), &value)
	return &value
}

func deployment(t *testing.T, resources map[string]*unstructured.Unstructured, namespace, name string) *appsv1.Deployment {
	t.Helper()
	var value appsv1.Deployment
	decode(t, find(t, resources, "Deployment", namespace, name), &value)
	return &value
}

func serviceAccount(t *testing.T, resources map[string]*unstructured.Unstructured, namespace, name string) *corev1.ServiceAccount {
	t.Helper()
	var value corev1.ServiceAccount
	decode(t, find(t, resources, "ServiceAccount", namespace, name), &value)
	return &value
}

func roleBinding(t *testing.T, resources map[string]*unstructured.Unstructured, namespace, name string) *rbacv1.RoleBinding {
	t.Helper()
	var value rbacv1.RoleBinding
	decode(t, find(t, resources, "RoleBinding", namespace, name), &value)
	return &value
}

func clusterRole(t *testing.T, resources map[string]*unstructured.Unstructured, name string) *rbacv1.ClusterRole {
	t.Helper()
	var value rbacv1.ClusterRole
	decode(t, find(t, resources, "ClusterRole", "", name), &value)
	return &value
}

func clusterRoleBinding(t *testing.T, resources map[string]*unstructured.Unstructured, name string) *rbacv1.ClusterRoleBinding {
	t.Helper()
	var value rbacv1.ClusterRoleBinding
	decode(t, find(t, resources, "ClusterRoleBinding", "", name), &value)
	return &value
}

func secret(t *testing.T, resources map[string]*unstructured.Unstructured, namespace, name string) *corev1.Secret {
	t.Helper()
	var value corev1.Secret
	decode(t, find(t, resources, "Secret", namespace, name), &value)
	return &value
}

func secretStringData(secret *corev1.Secret) map[string]string {
	data := make(map[string]string, len(secret.Data))
	for key, value := range secret.Data {
		data[key] = string(value)
	}
	return data
}

func serviceFixture(t *testing.T, resources map[string]*unstructured.Unstructured, namespace, name string) *corev1.Service {
	t.Helper()
	var value corev1.Service
	decode(t, find(t, resources, "Service", namespace, name), &value)
	return &value
}

func decode(t *testing.T, object *unstructured.Unstructured, out any) {
	t.Helper()
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, out); err != nil {
		t.Fatalf("decode %s %s: %v", object.GetKind(), object.GetName(), err)
	}
}

func nestedString(t *testing.T, object *unstructured.Unstructured, fields ...string) string {
	t.Helper()
	value, found, err := unstructured.NestedString(object.Object, fields...)
	if err != nil || !found {
		t.Fatalf("nested string %v: found=%v err=%v", fields, found, err)
	}
	return value
}

func envMap(env []corev1.EnvVar) map[string]string {
	values := make(map[string]string, len(env))
	for _, variable := range env {
		values[variable.Name] = variable.Value
	}
	return values
}

func equalStringMap(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

func hasVolume(volumes []corev1.Volume, name, secretName string) bool {
	for _, volume := range volumes {
		if volume.Name != name {
			continue
		}
		if volume.Secret == nil {
			return false
		}
		return volume.Secret.SecretName == secretName
	}
	return false
}

func hasVolumeMount(mounts []corev1.VolumeMount, name, path string) bool {
	for _, mount := range mounts {
		if mount.Name == name && mount.MountPath == path {
			return true
		}
	}
	return false
}

func hasPolicyRule(rules []rbacv1.PolicyRule, apiGroup, resource string, verbs []string) bool {
	for _, rule := range rules {
		if !contains(rule.APIGroups, apiGroup) || !contains(rule.Resources, resource) {
			continue
		}
		for _, verb := range verbs {
			if !contains(rule.Verbs, verb) {
				return false
			}
		}
		return true
	}
	return false
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func count(resources map[string]*unstructured.Unstructured, kind, name string) int {
	matches := 0
	for _, resource := range resources {
		if resource.GetKind() == kind && resource.GetName() == name {
			matches++
		}
	}
	return matches
}

func hasKind(resources map[string]*unstructured.Unstructured, kind string) bool {
	for _, resource := range resources {
		if resource.GetKind() == kind {
			return true
		}
	}
	return false
}

func assertNoDispatcherResources(t *testing.T, resources map[string]*unstructured.Unstructured) {
	t.Helper()
	for key, resource := range resources {
		if resource.GetName() == "dispatcher" {
			t.Errorf("unexpected dispatcher resource %s", key)
		}
	}
}

func assertNoWebhookResources(t *testing.T, resources map[string]*unstructured.Unstructured) {
	t.Helper()
	for _, name := range []string{"webhooks"} {
		for _, kind := range []string{"ConfigMap", "Deployment", "Service"} {
			if _, ok := resources[resourceKey(kind, releaseNamespace, name)]; ok {
				t.Errorf("unexpected %s %s with webhooks disabled", kind, name)
			}
		}
	}
	if hasKind(resources, "Certificate") {
		t.Error("unexpected Certificate with webhooks disabled")
	}
}

func assertWebhookLabels(t *testing.T, labels map[string]string, wantName bool) {
	t.Helper()
	if got := labels["app.kubernetes.io/managed-by"]; got != "Helm" {
		t.Errorf("managed-by label = %q, want Helm", got)
	}
	if got := labels["app.kubernetes.io/component"]; got != "webhooks" {
		t.Errorf("component label = %q, want webhooks", got)
	}
	if wantName {
		if got := labels["app.kubernetes.io/name"]; got != "webhooks" {
			t.Errorf("name label = %q, want webhooks", got)
		}
	}
}

func assertNoTLSSecret(t *testing.T, resources map[string]*unstructured.Unstructured) {
	t.Helper()
	if _, ok := resources[resourceKey("Secret", releaseNamespace, "octoba-webhooks-tls")]; ok {
		t.Error("chart rendered the cert-manager-owned TLS Secret")
	}
}

func assertChartLabels(t *testing.T, resources map[string]*unstructured.Unstructured) {
	t.Helper()
	for key, resource := range resources {
		labels := resource.GetLabels()
		if labels["app.kubernetes.io/managed-by"] != "Helm" {
			t.Errorf("%s managed-by label = %q, want Helm", key, labels["app.kubernetes.io/managed-by"])
		}
		for _, forbidden := range []string{"app.kubernetes.io/part-of", "app.kubernetes.io/instance"} {
			if _, ok := labels[forbidden]; ok {
				t.Errorf("%s has %s label", key, forbidden)
			}
		}
	}
}

type fakeProvider struct {
	client dynamic.Interface
}

func newFakeProvider(objects ...*unstructured.Unstructured) fakeProvider {
	runtimeObjects := make([]runtime.Object, len(objects))
	for index, object := range objects {
		runtimeObjects[index] = object
	}
	return fakeProvider{client: dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), runtimeObjects...)}
}

func (p fakeProvider) GetClientFor(apiVersion, kind string) (dynamic.NamespaceableResourceInterface, bool, error) {
	switch kind {
	case "Namespace":
		return p.client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}), false, nil
	case "Secret":
		return p.client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}), true, nil
	default:
		return nil, false, fmt.Errorf("fake client: unexpected %s %s", apiVersion, kind)
	}
}

func namespaceObject(name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata":   map[string]any{"name": name},
	}}
}

func natsSecretObject(namespace, name string, data map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]any{"name": name, "namespace": namespace},
		"type":       "Opaque",
		"data":       data,
	}}
}
