// SPDX-License-Identifier: Elastic-2.0

package push

import (
	"bytes"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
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
		if got := publicAddress(net.ParseIP(tt.ip)); got != tt.want {
			t.Errorf("publicAddress(%s) = %v, want %v", tt.ip, got, tt.want)
		}
	}
}

func TestAFullQueueDropsAndLogsOnce(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	s := New(Options{PublicKey: "p", PrivateKey: "k", Subject: "mailto:a@example.com", Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	s.startMu.Do(func() {}) // No worker: the queue fills.
	for range queueSize + 20 {
		s.InboxItem(t.Context(), uuid.New())
	}
	if len(s.queue) != queueSize {
		t.Errorf("queued = %d, want %d", len(s.queue), queueSize)
	}
	if n := strings.Count(logs.String(), "the queue is full"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, logs.String())
	}
}

func TestCloseEndsTheWorker(t *testing.T) {
	t.Parallel()
	s := New(Options{PublicKey: "p", PrivateKey: "k", Subject: "mailto:a@example.com", Logger: slog.New(slog.DiscardHandler)})
	s.startMu.Do(func() { go s.work() })
	done := make(chan struct{})
	go func() { s.Close(t.Context()); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
	s.InboxItem(t.Context(), uuid.New()) // Nothing is queued after Close, and nothing panics.
	if len(s.queue) != 0 {
		t.Errorf("queued after Close = %d", len(s.queue))
	}
	s.Close(t.Context()) // A second call returns.
}
