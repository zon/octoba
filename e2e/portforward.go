//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"sync"
	"testing"
	"time"
)

const portForwardTimeout = 30 * time.Second

var portForwardLine = regexp.MustCompile(`^Forwarding from 127\.0\.0\.1:([0-9]+) -> `)

type syncBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *syncBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(data)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func portForwardArgs(c cluster, namespace, service string, port int32) []string {
	args := []string{
		"port-forward",
		"--namespace", namespace,
		"--address", "127.0.0.1",
		"service/" + service,
		fmt.Sprintf(":%d", port),
	}
	if c.context == "" {
		return args
	}
	return append([]string{"--context", c.context}, args...)
}

func portForwardURL(line string) (string, bool) {
	match := portForwardLine.FindStringSubmatch(line)
	if match == nil {
		return "", false
	}
	return "https://127.0.0.1:" + match[1], true
}

func startServicePortForward(t *testing.T, ctx context.Context, namespace, service string, port int32) string {
	t.Helper()

	ctx, cancel := context.WithCancel(ctx)
	command := exec.CommandContext(ctx, "kubectl", portForwardArgs(e2eCluster, namespace, service, port)...)
	command.Env = clusterEnvironment(e2eCluster)
	stdout, err := command.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatalf("start port-forward for Service %q: %v", service, err)
	}
	var stderr syncBuffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		cancel()
		t.Fatalf("start port-forward for Service %q: %v", service, err)
	}
	t.Cleanup(func() {
		cancel()
		_ = command.Wait()
	})

	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
	}()

	timeout := time.NewTimer(portForwardTimeout)
	defer timeout.Stop()
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("port-forward for Service %q stopped before it was ready\n%s", service, stderr.String())
			}
			if url, ok := portForwardURL(line); ok {
				return url
			}
		case <-timeout.C:
			t.Fatalf("port-forward for Service %q was not ready after %s\n%s", service, portForwardTimeout, stderr.String())
		case <-ctx.Done():
			t.Fatalf("port-forward for Service %q stopped: %v\n%s", service, ctx.Err(), stderr.String())
		}
	}
}
