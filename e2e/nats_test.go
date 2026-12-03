//go:build e2e

package e2e

import (
	"net"
	"testing"
)

func TestHostAddressForNode(t *testing.T) {
	networks := []*net.IPNet{
		{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
		{IP: net.ParseIP("172.18.0.1"), Mask: net.CIDRMask(16, 32)},
	}

	t.Run("matching network", func(t *testing.T) {
		if got := hostAddressForNode(net.ParseIP("172.18.0.2"), networks); got != "172.18.0.1" {
			t.Errorf("hostAddressForNode = %q, want 172.18.0.1", got)
		}
	})

	t.Run("no matching network", func(t *testing.T) {
		if got := hostAddressForNode(net.ParseIP("10.0.0.2"), networks); got != "" {
			t.Errorf("hostAddressForNode = %q, want empty", got)
		}
	})

	t.Run("IPv6 node", func(t *testing.T) {
		if got := hostAddressForNode(net.ParseIP("fd00::2"), networks); got != "" {
			t.Errorf("hostAddressForNode = %q, want empty", got)
		}
	})
}

func TestNATSURL(t *testing.T) {
	if got := natsURL("172.18.0.1", 4222); got != "nats://172.18.0.1:4222" {
		t.Errorf("natsURL = %q, want nats://172.18.0.1:4222", got)
	}
	if got := natsURL("fd00::1", 4222); got != "nats://[fd00::1]:4222" {
		t.Errorf("natsURL = %q, want nats://[fd00::1]:4222", got)
	}
}

func TestStartNATSAuth(t *testing.T) {
	for _, test := range []struct {
		name string
		auth natsAuth
	}{
		{name: "token", auth: natsAuth{token: "secret"}},
		{name: "username and password", auth: natsAuth{username: "octoba", password: "secret"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := startNATS(t, test.auth)
			connection := server.connect(t)
			if !connection.IsConnected() {
				t.Fatal("NATS connection is not connected")
			}
		})
	}
}
