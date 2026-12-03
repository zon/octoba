package webhooks

import (
	"crypto/tls"
	"testing"
)

func TestGatewayTLSMinimumVersion(t *testing.T) {
	gateway := &Gateway{}

	config := gateway.TLSConfig()
	if config.MinVersion != tls.VersionTLS12 {
		t.Errorf("TLS minimum version = %d, want %d", config.MinVersion, tls.VersionTLS12)
	}
}

func TestGatewayTLSConfigNeedsCertificate(t *testing.T) {
	gateway := &Gateway{}

	_, err := gateway.TLSConfig().GetCertificate(&tls.ClientHelloInfo{})
	if err == nil {
		t.Fatal("GetCertificate() error = nil, want an error without a loaded certificate")
	}
}
