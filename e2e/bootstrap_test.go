//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	"go.yaml.in/yaml/v3"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/retry"
)

const bootstrapTimeout = 2 * time.Minute

var (
	e2eBinary     string
	e2eCluster    cluster
	e2eSetupError string
	e2eSequence   atomic.Uint64
)

type cluster struct {
	client     kubernetes.Interface
	dynamic    dynamic.Interface
	kubeconfig string
	context    string
	kindName   string
	natsHost   string
	tempDir    string
}

type natsAuth struct {
	username string
	password string
	token    string
}

type natsServer struct {
	url  string
	auth natsAuth
}

type expectedBootstrap struct {
	namespace       string
	natsURL         string
	natsSecret      string
	auth            string
	stream          string
	payload         string
	attempts        string
	dispatchTimeout string
	workflowTTL     string
	image           string
}

type renderedClusterConfig struct {
	NATS struct {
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

func TestMain(m *testing.M) {
	root, err := repositoryRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "find repository root: %v\n", err)
		os.Exit(1)
	}

	binDir, err := os.MkdirTemp("", "octoba-e2e-bin-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create binary directory: %v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(binDir)

	e2eBinary = filepath.Join(binDir, "octoba")
	if output, err := runIn(root, "go", "build", "-o", e2eBinary, "./cmd/octoba"); err != nil {
		fmt.Fprintf(os.Stderr, "build octoba: %v\n%s\n", err, output)
		os.Exit(1)
	}

	e2eCluster, err = ensureCluster()
	if err != nil {
		e2eSetupError = err.Error()
	} else if e2eCluster.natsHost, err = clusterNATSHost(e2eCluster); err != nil {
		e2eSetupError = err.Error()
	} else if err := ensureImages(e2eCluster, root); err != nil {
		fmt.Fprintf(os.Stderr, "prepare end-to-end images: %v\n", err)
		cleanupCluster(e2eCluster)
		os.Exit(1)
	} else if err := ensureArgo(e2eCluster); err != nil {
		fmt.Fprintf(os.Stderr, "prepare Argo Workflows: %v\n", err)
		cleanupCluster(e2eCluster)
		os.Exit(1)
	}

	code := m.Run()
	cleanupCluster(e2eCluster)
	os.Exit(code)
}

func TestBootstrapOnKind(t *testing.T) {
	if e2eSetupError != "" {
		t.Skipf("end-to-end environment unavailable: %s", e2eSetupError)
	}

	t.Run("shared resources are created", func(t *testing.T) {
		ctx := context.Background()
		namespace := newTestNamespace(t, ctx)
		unmanaged := createUnmanagedConfigMap(t, ctx, namespace)

		first := startNATS(t, natsAuth{username: "octoba", password: "secret"})
		stream := addStream(t, first, "orders")
		createSecret(t, ctx, namespace, "nats", map[string][]byte{
			"username": []byte("octoba"),
			"password": []byte("secret"),
		})

		expectation := expectedBootstrap{
			namespace:       namespace,
			natsURL:         first.url,
			natsSecret:      "nats",
			auth:            "basic",
			stream:          stream,
			payload:         serverPayload(t, first),
			attempts:        "5",
			dispatchTimeout: "1h",
			workflowTTL:     "168h",
			image:           e2eReleaseImage.String(),
		}

		runBootstrap(t, bootstrapArgs(expectation, first, e2eReleaseImage.repository, e2eReleaseImage.tag))

		assertSharedResources(t, ctx, expectation)
		assertUnmanagedConfigMap(t, ctx, unmanaged)
	})

	t.Run("rerun updates shared resources", func(t *testing.T) {
		ctx := context.Background()
		namespace := newTestNamespace(t, ctx)
		unmanaged := createUnmanagedConfigMap(t, ctx, namespace)

		first := startNATS(t, natsAuth{username: "octoba", password: "secret"})
		stream := addStream(t, first, "orders")
		createSecret(t, ctx, namespace, "nats", map[string][]byte{
			"username": []byte("octoba"),
			"password": []byte("secret"),
		})
		initial := expectedBootstrap{
			namespace:       namespace,
			natsURL:         first.url,
			natsSecret:      "nats",
			auth:            "basic",
			stream:          stream,
			payload:         serverPayload(t, first),
			attempts:        "5",
			dispatchTimeout: "1h",
			workflowTTL:     "168h",
			image:           e2eReleaseImage.String(),
		}

		runBootstrap(t, bootstrapArgs(initial, first, e2eReleaseImage.repository, e2eReleaseImage.tag))
		assertSharedResources(t, ctx, initial)
		markResourcesStale(t, ctx, namespace)

		second := startNATS(t, natsAuth{token: "renewed-secret"})
		renewedStream := addStream(t, second, "events")
		createSecret(t, ctx, namespace, "nats-renewed", map[string][]byte{
			"token": []byte("renewed-secret"),
		})
		renewedImage := e2eReleaseImage.withTag(e2eReleaseImage.tag + "-renewed")
		renewed := expectedBootstrap{
			namespace:       namespace,
			natsURL:         second.url,
			natsSecret:      "nats-renewed",
			auth:            "token",
			stream:          renewedStream,
			payload:         "512k",
			attempts:        "3",
			dispatchTimeout: "30m",
			workflowTTL:     "24h",
			image:           renewedImage.String(),
		}

		args := bootstrapArgs(renewed, second, renewedImage.repository, renewedImage.tag)
		args = append(args, "--nats-max-payload", "512K")
		runBootstrap(t, args)

		assertSharedResources(t, ctx, renewed)
		assertUnmanagedConfigMap(t, ctx, unmanaged)
	})
}

func newTestNamespace(t *testing.T, ctx context.Context) string {
	t.Helper()

	namespace := uniqueName("namespace")
	createNamespace(t, ctx, namespace)
	t.Cleanup(func() {
		_ = e2eCluster.client.CoreV1().Namespaces().Delete(ctx, namespace, metav1.DeleteOptions{})
		_ = e2eCluster.client.RbacV1().ClusterRoles().Delete(ctx, bootstrap.ClusterRoleName, metav1.DeleteOptions{})
		_ = e2eCluster.client.RbacV1().ClusterRoles().Delete(ctx, bootstrap.WorkflowClusterRoleName, metav1.DeleteOptions{})
	})
	return namespace
}

func ensureCluster() (cluster, error) {
	contextName := os.Getenv("OCTOBA_E2E_CONTEXT")
	if contextName != "" {
		existing, err := existingCluster()
		if err != nil {
			return cluster{}, fmt.Errorf("connect to Kubernetes context %q: %w", contextName, err)
		}
		return existing, nil
	}

	if _, err := exec.LookPath("kind"); err == nil {
		return createKindCluster()
	}

	existing, err := existingCluster()
	if err != nil {
		return cluster{}, fmt.Errorf("connect to Kubernetes: %v; kind not found", err)
	}
	return existing, nil
}

func existingCluster() (cluster, error) {
	contextName := os.Getenv("OCTOBA_E2E_CONTEXT")
	overrides := &clientcmd.ConfigOverrides{}
	if contextName != "" {
		overrides.CurrentContext = contextName
	}
	clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		overrides,
	)
	if contextName == "" {
		raw, err := clientConfig.RawConfig()
		if err == nil {
			contextName = raw.CurrentContext
		}
	}
	config, err := clientConfig.ClientConfig()
	if err != nil {
		return cluster{}, err
	}

	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return cluster{}, err
	}
	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		return cluster{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{Limit: 1}); err != nil {
		return cluster{}, err
	}
	return cluster{
		client:     client,
		dynamic:    dynamicClient,
		kubeconfig: os.Getenv("KUBECONFIG"),
		context:    contextName,
		kindName:   kindClusterName(contextName),
	}, nil
}

func kindClusterName(contextName string) string {
	if !strings.HasPrefix(contextName, "kind-") {
		return ""
	}
	return strings.TrimPrefix(contextName, "kind-")
}

func createKindCluster() (cluster, error) {
	name := fmt.Sprintf("octoba-e2e-%d", os.Getpid())
	dir, err := os.MkdirTemp("", "octoba-e2e-kind-")
	if err != nil {
		return cluster{}, err
	}
	kubeconfig := filepath.Join(dir, "kubeconfig")

	if output, err := run("kind", "create", "cluster", "--name", name, "--wait", "180s"); err != nil {
		_ = os.RemoveAll(dir)
		return cluster{}, fmt.Errorf("create kind cluster: %v\n%s", err, output)
	}
	if output, err := run("kind", "export", "kubeconfig", "--name", name, "--kubeconfig", kubeconfig); err != nil {
		_, _ = run("kind", "delete", "cluster", "--name", name)
		_ = os.RemoveAll(dir)
		return cluster{}, fmt.Errorf("export kind kubeconfig: %v\n%s", err, output)
	}

	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: kubeconfig},
		&clientcmd.ConfigOverrides{},
	).ClientConfig()
	if err != nil {
		_, _ = run("kind", "delete", "cluster", "--name", name)
		_ = os.RemoveAll(dir)
		return cluster{}, err
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		_, _ = run("kind", "delete", "cluster", "--name", name)
		_ = os.RemoveAll(dir)
		return cluster{}, err
	}
	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		_, _ = run("kind", "delete", "cluster", "--name", name)
		_ = os.RemoveAll(dir)
		return cluster{}, err
	}

	return cluster{
		client:     client,
		dynamic:    dynamicClient,
		kubeconfig: kubeconfig,
		context:    "kind-" + name,
		kindName:   name,
		tempDir:    dir,
	}, nil
}

func cleanupCluster(c cluster) {
	if c.kindName != "" {
		_, _ = run("kind", "delete", "cluster", "--name", c.kindName)
	}
	if c.tempDir != "" {
		_ = os.RemoveAll(c.tempDir)
	}
}

func clusterNATSHost(c cluster) (string, error) {
	if host := strings.TrimSpace(os.Getenv("OCTOBA_E2E_NATS_HOST")); host != "" {
		return host, nil
	}
	if c.kindName == "" || c.client == nil {
		return "127.0.0.1", nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nodes, err := c.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return "", fmt.Errorf("list kind nodes: %w", err)
	}
	networks, err := hostNetworks()
	if err != nil {
		return "", err
	}
	for _, node := range nodes.Items {
		for _, address := range node.Status.Addresses {
			if address.Type != corev1.NodeInternalIP {
				continue
			}
			if host := hostAddressForNode(net.ParseIP(address.Address), networks); host != "" {
				return host, nil
			}
		}
	}
	return "", fmt.Errorf("find a host address on the kind node network")
}

func hostNetworks() ([]*net.IPNet, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list host interfaces: %w", err)
	}

	var networks []*net.IPNet
	for _, networkInterface := range interfaces {
		if networkInterface.Flags&net.FlagUp == 0 || networkInterface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := networkInterface.Addrs()
		if err != nil {
			return nil, fmt.Errorf("read host interface %q: %w", networkInterface.Name, err)
		}
		for _, address := range addresses {
			network, ok := address.(*net.IPNet)
			if !ok || network.IP.To4() == nil || network.IP.IsLoopback() {
				continue
			}
			networks = append(networks, network)
		}
	}
	return networks, nil
}

func hostAddressForNode(nodeIP net.IP, networks []*net.IPNet) string {
	node := nodeIP.To4()
	if node == nil {
		return ""
	}
	for _, network := range networks {
		if network == nil {
			continue
		}
		address := network.IP.To4()
		if address == nil || address.IsLoopback() {
			continue
		}
		if network.Contains(node) {
			return address.String()
		}
	}
	return ""
}

func runIn(dir, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	return cmd.CombinedOutput()
}

func run(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func startNATS(t *testing.T, auth natsAuth) *natsServer {
	t.Helper()

	options := &natsserver.Options{
		Host:      "0.0.0.0",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
		NoSigs:    true,
	}
	if auth.token != "" {
		options.Authorization = auth.token
	} else {
		options.Username = auth.username
		options.Password = auth.password
	}

	server, err := natsserver.NewServer(options)
	if err != nil {
		t.Fatalf("create NATS server: %v", err)
	}
	go server.Start()
	if !server.ReadyForConnections(10 * time.Second) {
		server.Shutdown()
		t.Fatal("NATS server did not become ready")
	}
	t.Cleanup(server.Shutdown)

	address, ok := server.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatal("NATS server has no TCP address")
	}
	host := e2eCluster.natsHost
	if host == "" {
		host = "127.0.0.1"
	}
	return &natsServer{url: natsURL(host, address.Port), auth: auth}
}

func natsURL(host string, port int) string {
	return "nats://" + net.JoinHostPort(host, fmt.Sprintf("%d", port))
}

func (s *natsServer) connect(t *testing.T) *nats.Conn {
	t.Helper()

	options := []nats.Option{nats.Timeout(10 * time.Second)}
	if s.auth.token != "" {
		options = append(options, nats.Token(s.auth.token))
	} else {
		options = append(options, nats.UserInfo(s.auth.username, s.auth.password))
	}
	connection, err := nats.Connect(s.url, options...)
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(connection.Close)
	return connection
}

func addStream(t *testing.T, server *natsServer, prefix string) string {
	t.Helper()

	name := uniqueName(prefix)
	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	// Start with no subjects. The repository or webhooks config under test
	// adds the exact subjects, so they cannot overlap an existing wildcard.
	if _, err := jetstream.AddStream(&nats.StreamConfig{
		Name:       name,
		Retention:  nats.LimitsPolicy,
		MaxAge:     24 * time.Hour,
		Duplicates: 2 * time.Hour,
	}); err != nil {
		t.Fatalf("add stream %q: %v", name, err)
	}
	return name
}

func serverPayload(t *testing.T, server *natsServer) string {
	t.Helper()

	connection := server.connect(t)
	return resource.NewQuantity(connection.MaxPayload(), resource.BinarySI).String()
}

func bootstrapArgs(expectation expectedBootstrap, server *natsServer, repository, tag string) []string {
	args := []string{
		"--namespace", expectation.namespace,
		"--nats-url", server.url,
		"--nats-secret", expectation.natsSecret,
		"--nats-stream", expectation.stream,
		"--dispatch-attempts", expectation.attempts,
		"--dispatch-timeout", expectation.dispatchTimeout,
		"--workflow-ttl", expectation.workflowTTL,
		"--image-repository", repository,
		"--image-tag", tag,
	}
	if e2eCluster.context != "" {
		args = append([]string{"--context", e2eCluster.context}, args...)
	}
	return args
}

func runBootstrap(t *testing.T, args []string) {
	t.Helper()

	runOctoba(t, "", bootstrapTimeout, append([]string{"bootstrap"}, args...)...)
}

func runOctoba(t *testing.T, dir string, timeout time.Duration, args ...string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, e2eBinary, args...)
	cmd.Dir = dir
	cmd.Env = commandEnvironment()
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("octoba %v: %v\n%s", args, err, output)
	}
}

func commandEnvironment() []string {
	return clusterEnvironment(e2eCluster)
}

func createNamespace(t *testing.T, ctx context.Context, name string) {
	t.Helper()

	if _, err := e2eCluster.client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create namespace %q: %v", name, err)
	}
}

func createSecret(t *testing.T, ctx context.Context, namespace, name string, data map[string][]byte) {
	t.Helper()

	if _, err := e2eCluster.client.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Data:       data,
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create Secret %q: %v", name, err)
	}
}

func createUnmanagedConfigMap(t *testing.T, ctx context.Context, namespace string) *corev1.ConfigMap {
	t.Helper()

	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "unmanaged",
			Namespace: namespace,
			Labels:    map[string]string{"owner": "someone-else"},
		},
		Data: map[string]string{"value": "keep"},
	}
	created, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Create(ctx, configMap, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create unmanaged ConfigMap: %v", err)
	}
	return created
}

func markResourcesStale(t *testing.T, ctx context.Context, namespace string) {
	t.Helper()

	label := map[string]string{"stale": "true"}

	retryUpdate(t, "cluster ConfigMap", func() error {
		configMap, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Get(ctx, bootstrap.ConfigMapName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		configMap.Labels = label
		configMap.Data = map[string]string{bootstrap.ConfigMapKey: "stale"}
		_, err = e2eCluster.client.CoreV1().ConfigMaps(namespace).Update(ctx, configMap, metav1.UpdateOptions{})
		return err
	})

	retryUpdate(t, "dispatcher Deployment", func() error {
		deployment, err := e2eCluster.client.AppsV1().Deployments(namespace).Get(ctx, bootstrap.DeploymentName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		deployment.Labels = label
		deployment.Spec.Template.Spec.Containers[0].Image = "stale:image"
		_, err = e2eCluster.client.AppsV1().Deployments(namespace).Update(ctx, deployment, metav1.UpdateOptions{})
		return err
	})

	retryUpdate(t, "dispatcher ServiceAccount", func() error {
		serviceAccount, err := e2eCluster.client.CoreV1().ServiceAccounts(namespace).Get(ctx, bootstrap.ServiceAccountName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		serviceAccount.Labels = label
		_, err = e2eCluster.client.CoreV1().ServiceAccounts(namespace).Update(ctx, serviceAccount, metav1.UpdateOptions{})
		return err
	})

	retryUpdate(t, "dispatcher ClusterRole", func() error {
		clusterRole, err := e2eCluster.client.RbacV1().ClusterRoles().Get(ctx, bootstrap.ClusterRoleName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		clusterRole.Labels = label
		clusterRole.Rules = nil
		_, err = e2eCluster.client.RbacV1().ClusterRoles().Update(ctx, clusterRole, metav1.UpdateOptions{})
		return err
	})

	retryUpdate(t, "workflow ClusterRole", func() error {
		workflowClusterRole, err := e2eCluster.client.RbacV1().ClusterRoles().Get(ctx, bootstrap.WorkflowClusterRoleName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		workflowClusterRole.Labels = label
		workflowClusterRole.Rules = nil
		_, err = e2eCluster.client.RbacV1().ClusterRoles().Update(ctx, workflowClusterRole, metav1.UpdateOptions{})
		return err
	})

	retryUpdate(t, "dispatcher RoleBinding", func() error {
		roleBinding, err := e2eCluster.client.RbacV1().RoleBindings(namespace).Get(ctx, bootstrap.RoleBindingName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		roleBinding.Labels = label
		_, err = e2eCluster.client.RbacV1().RoleBindings(namespace).Update(ctx, roleBinding, metav1.UpdateOptions{})
		return err
	})
}

// retryUpdate runs update until it succeeds, transparently re-reading the
// object after a resourceVersion conflict. Controllers may update an object's
// status between our read and write, so a single Get then Update can race.
func retryUpdate(t *testing.T, what string, update func() error) {
	t.Helper()

	if err := retry.RetryOnConflict(retry.DefaultRetry, update); err != nil {
		t.Fatalf("mark %s stale: %v", what, err)
	}
}

func assertSharedResources(t *testing.T, ctx context.Context, expectation expectedBootstrap) {
	t.Helper()

	assertClusterConfigMap(t, ctx, expectation)
	assertDeployment(t, ctx, expectation)
	assertServiceAccount(t, ctx, expectation)
	assertClusterRole(t, ctx)
	assertWorkflowClusterRole(t, ctx)
	assertRoleBinding(t, ctx, expectation)
}

func assertClusterConfigMap(t *testing.T, ctx context.Context, expectation expectedBootstrap) {
	t.Helper()

	configMap, err := e2eCluster.client.CoreV1().ConfigMaps(expectation.namespace).Get(ctx, bootstrap.ConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster ConfigMap: %v", err)
	}
	assertLabels(t, configMap.Labels)

	var config renderedClusterConfig
	if err := yaml.Unmarshal([]byte(configMap.Data[bootstrap.ConfigMapKey]), &config); err != nil {
		t.Fatalf("decode cluster config: %v", err)
	}
	if config.NATS.URL != expectation.natsURL {
		t.Errorf("nats.url = %q, want %q", config.NATS.URL, expectation.natsURL)
	}
	if config.NATS.Secret != expectation.natsSecret {
		t.Errorf("nats.secret = %q, want %q", config.NATS.Secret, expectation.natsSecret)
	}
	if config.NATS.Auth != expectation.auth {
		t.Errorf("nats.auth = %q, want %q", config.NATS.Auth, expectation.auth)
	}
	if config.NATS.TLS {
		t.Error("nats.tls = true, want false")
	}
	if config.NATS.Stream != expectation.stream {
		t.Errorf("nats.stream = %q, want %q", config.NATS.Stream, expectation.stream)
	}
	if config.Limits.NATSPayload != expectation.payload {
		t.Errorf("limits.natsPayload = %q, want %q", config.Limits.NATSPayload, expectation.payload)
	}
	if fmt.Sprint(config.Limits.DispatchAttempts) != expectation.attempts {
		t.Errorf("limits.dispatchAttempts = %d, want %s", config.Limits.DispatchAttempts, expectation.attempts)
	}
	if config.Limits.DispatchTimeout != expectation.dispatchTimeout {
		t.Errorf("limits.dispatchTimeout = %q, want %q", config.Limits.DispatchTimeout, expectation.dispatchTimeout)
	}
	if config.Limits.WorkflowTTL != expectation.workflowTTL {
		t.Errorf("limits.workflowTTL = %q, want %q", config.Limits.WorkflowTTL, expectation.workflowTTL)
	}
}

func assertDeployment(t *testing.T, ctx context.Context, expectation expectedBootstrap) {
	t.Helper()

	deployment, err := e2eCluster.client.AppsV1().Deployments(expectation.namespace).Get(ctx, bootstrap.DeploymentName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher Deployment: %v", err)
	}
	assertLabels(t, deployment.Labels)
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 {
		t.Errorf("Deployment replicas = %v, want 1", deployment.Spec.Replicas)
	}
	if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		t.Errorf("Deployment strategy = %q, want %q", deployment.Spec.Strategy.Type, appsv1.RecreateDeploymentStrategyType)
	}
	if deployment.Spec.Template.Spec.ServiceAccountName != bootstrap.ServiceAccountName {
		t.Errorf("Deployment service account = %q, want %q", deployment.Spec.Template.Spec.ServiceAccountName, bootstrap.ServiceAccountName)
	}
	if len(deployment.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("got %d containers, want 1", len(deployment.Spec.Template.Spec.Containers))
	}

	container := deployment.Spec.Template.Spec.Containers[0]
	if container.Image != expectation.image {
		t.Errorf("container image = %q, want %q", container.Image, expectation.image)
	}
	if strings.Join(container.Command, " ") != "octoba dispatcher" {
		t.Errorf("container command = %v, want [octoba dispatcher]", container.Command)
	}

	environment := make(map[string]string, len(container.Env))
	for _, value := range container.Env {
		environment[value.Name] = value.Value
	}
	for name, want := range map[string]string{
		bootstrap.EnvNATSURL:          expectation.natsURL,
		bootstrap.EnvNATSSecret:       expectation.natsSecret,
		bootstrap.EnvNATSAuth:         expectation.auth,
		bootstrap.EnvNATSTLS:          "false",
		bootstrap.EnvNATSStream:       expectation.stream,
		bootstrap.EnvNATSMaxPayload:   expectation.payload,
		bootstrap.EnvDispatchAttempts: expectation.attempts,
		bootstrap.EnvDispatchTimeout:  expectation.dispatchTimeout,
		bootstrap.EnvWorkflowTTL:      expectation.workflowTTL,
	} {
		if got := environment[name]; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func assertServiceAccount(t *testing.T, ctx context.Context, expectation expectedBootstrap) {
	t.Helper()

	serviceAccount, err := e2eCluster.client.CoreV1().ServiceAccounts(expectation.namespace).Get(ctx, bootstrap.ServiceAccountName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ServiceAccount: %v", err)
	}
	assertLabels(t, serviceAccount.Labels)
}

func assertClusterRole(t *testing.T, ctx context.Context) {
	t.Helper()

	clusterRole, err := e2eCluster.client.RbacV1().ClusterRoles().Get(ctx, bootstrap.ClusterRoleName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ClusterRole: %v", err)
	}
	assertLabels(t, clusterRole.Labels)
	assertRule(t, clusterRole.Rules, "", "configmaps", []string{"list", "watch", "create", "get", "update", "delete"})
	assertRule(t, clusterRole.Rules, "argoproj.io", "workflows", []string{"create", "get"})
}

func assertWorkflowClusterRole(t *testing.T, ctx context.Context) {
	t.Helper()

	clusterRole, err := e2eCluster.client.RbacV1().ClusterRoles().Get(ctx, bootstrap.WorkflowClusterRoleName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get workflow ClusterRole: %v", err)
	}
	assertLabels(t, clusterRole.Labels)
	assertRule(t, clusterRole.Rules, "argoproj.io", "workflowtaskresults", []string{"create", "patch"})
}

func assertRoleBinding(t *testing.T, ctx context.Context, expectation expectedBootstrap) {
	t.Helper()

	roleBinding, err := e2eCluster.client.RbacV1().RoleBindings(expectation.namespace).Get(ctx, bootstrap.RoleBindingName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher RoleBinding: %v", err)
	}
	assertLabels(t, roleBinding.Labels)
	if roleBinding.RoleRef.Kind != "ClusterRole" || roleBinding.RoleRef.Name != bootstrap.ClusterRoleName {
		t.Errorf("RoleRef = %+v, want ClusterRole %q", roleBinding.RoleRef, bootstrap.ClusterRoleName)
	}
	if len(roleBinding.Subjects) != 1 {
		t.Fatalf("RoleBinding subjects = %+v, want one dispatcher ServiceAccount", roleBinding.Subjects)
	}
	subject := roleBinding.Subjects[0]
	if subject.Kind != rbacv1.ServiceAccountKind || subject.Name != bootstrap.ServiceAccountName || subject.Namespace != expectation.namespace {
		t.Errorf("RoleBinding subject = %+v, want %s/%s", subject, expectation.namespace, bootstrap.ServiceAccountName)
	}
}

func assertUnmanagedConfigMap(t *testing.T, ctx context.Context, configMap *corev1.ConfigMap) {
	t.Helper()

	current, err := e2eCluster.client.CoreV1().ConfigMaps(configMap.Namespace).Get(ctx, configMap.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get unmanaged ConfigMap: %v", err)
	}
	if current.Labels["owner"] != "someone-else" || current.Data["value"] != "keep" {
		t.Errorf("unmanaged ConfigMap changed: labels = %v, data = %v", current.Labels, current.Data)
	}
	if current.ResourceVersion != configMap.ResourceVersion {
		t.Errorf("unmanaged ConfigMap resource version = %q, want unchanged %q", current.ResourceVersion, configMap.ResourceVersion)
	}
}

func assertLabels(t *testing.T, labels map[string]string) {
	t.Helper()

	if got := labels["app.kubernetes.io/managed-by"]; got != "Octoba" {
		t.Errorf("managed-by label = %q, want Octoba", got)
	}
	if got := labels["app.kubernetes.io/component"]; got != "common" {
		t.Errorf("component label = %q, want common", got)
	}
	if _, ok := labels["app.kubernetes.io/part-of"]; ok {
		t.Errorf("unexpected part-of label: %v", labels)
	}
	if _, ok := labels["app.kubernetes.io/instance"]; ok {
		t.Errorf("unexpected instance label: %v", labels)
	}
	if _, ok := labels["stale"]; ok {
		t.Errorf("stale label remains after rerun: %v", labels)
	}
}

func assertRule(t *testing.T, rules []rbacv1.PolicyRule, group, resource string, verbs []string) {
	t.Helper()

	for _, rule := range rules {
		if !contains(rule.APIGroups, group) || !contains(rule.Resources, resource) {
			continue
		}
		for _, verb := range verbs {
			if !contains(rule.Verbs, verb) {
				t.Errorf("%s/%s rule missing verb %q: %v", group, resource, verb, rule.Verbs)
			}
		}
		return
	}
	t.Errorf("missing %s/%s rule in %+v", group, resource, rules)
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func uniqueName(prefix string) string {
	return fmt.Sprintf("octoba-e2e-%s-%d-%d", prefix, os.Getpid(), e2eSequence.Add(1))
}

func repositoryRoot() (string, error) {
	if _, file, _, ok := runtime.Caller(0); ok {
		root := filepath.Dir(filepath.Dir(file))
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root, nil
		}
	}

	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("find go.mod above %s", dir)
		}
		dir = parent
	}
}
