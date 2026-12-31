// SPDX-License-Identifier: Elastic-2.0

package webhook

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicAddress(t *testing.T) {
	t.Parallel()
	tests := []struct {
		ip   string
		want bool
	}{
		{"93.184.216.34", true},
		{"2606:4700:4700::1111", true},
		{"127.0.0.1", false},
		{"::1", false},
		{"10.1.2.3", false},
		{"192.168.0.1", false},
		{"172.16.5.5", false},
		{"169.254.169.254", false},
		{"0.0.0.0", false},
		{"100.64.0.1", false},
		{"100.127.255.255", false},
		{"100.128.0.1", true},
		{"64:ff9b::7f00:1", false},
		{"64:ff9b::808:808", false},
		{"fd00::1", false},
		{"224.0.0.1", false},
	}
	for _, tt := range tests {
		if got := PublicAddress(net.ParseIP(tt.ip)); got != tt.want {
			t.Errorf("PublicAddress(%s) = %v, want %v", tt.ip, got, tt.want)
		}
	}
}

func TestSign(t *testing.T) {
	t.Parallel()
	const want = "sha256=515aae133b435d4000956731f68ae5cf5eb85d4f0dc6a546d2bfcd3595ec1ae1"
	if got := Sign([]byte("key"), []byte("body")); got != want {
		t.Errorf("Sign = %q, want %q", got, want)
	}
	if Sign([]byte("other"), []byte("body")) == want {
		t.Error("another key gave the same signature")
	}
}

func TestSafeClientRefusesLoopback(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	t.Cleanup(srv.Close)
	resp, err := SafeClient().Get(srv.URL) //nolint:noctx // A test of the client itself.
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("the client reached a loopback address")
	}
	if !strings.Contains(err.Error(), "the address is not public") {
		t.Fatalf("loopback refusal = %v", err)
	}
}
