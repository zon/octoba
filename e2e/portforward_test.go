//go:build e2e

package e2e

import (
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestPortForwardArgs(t *testing.T) {
	tests := []struct {
		name    string
		context string
		want    []string
	}{
		{
			name: "without a context",
			want: []string{
				"port-forward", "--namespace", "octoba",
				"--address", "127.0.0.1",
				"service/webhooks", ":443",
			},
		},
		{
			name:    "with a context",
			context: "kind-octoba-e2e",
			want: []string{
				"--context", "kind-octoba-e2e",
				"port-forward", "--namespace", "octoba",
				"--address", "127.0.0.1",
				"service/webhooks", ":443",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			args := portForwardArgs(cluster{context: test.context}, "octoba", "webhooks", 443)
			if !reflect.DeepEqual(args, test.want) {
				t.Errorf("portForwardArgs() = %v, want %v", args, test.want)
			}
		})
	}
}

func TestPortForwardURL(t *testing.T) {
	url, ok := portForwardURL("Forwarding from 127.0.0.1:43210 -> 443")
	if !ok {
		t.Fatal("portForwardURL() did not match the forwarding line")
	}
	if url != "https://127.0.0.1:43210" {
		t.Errorf("portForwardURL() = %q, want %q", url, "https://127.0.0.1:43210")
	}

	if _, ok := portForwardURL("Forwarding from [::1]:43210 -> 443"); ok {
		t.Error("portForwardURL() matched an IPv6 forwarding line, want only the chosen address")
	}
}

func TestSyncBufferConcurrentAccess(t *testing.T) {
	const writes = 1000
	const line = "line\n"

	var buffer syncBuffer
	var wait sync.WaitGroup
	wait.Add(1)
	go func() {
		defer wait.Done()
		for range writes {
			if _, err := buffer.Write([]byte(line)); err != nil {
				t.Errorf("Write() error = %v", err)
				return
			}
		}
	}()
	for range writes {
		_ = buffer.String()
	}
	wait.Wait()

	if got, want := buffer.String(), strings.Repeat(line, writes); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
