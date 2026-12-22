// SPDX-License-Identifier: Elastic-2.0

package runnerhub

// OpenStoreLimit opens a store with a small limit, for tests.
func OpenStoreLimit(dir string, limit int64) (*Store, error) { return openStore(dir, limit) }

// ForgetAcked empties the set of acknowledged runs, as a restart does.
func (h *Hub) ForgetAcked() {
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.acked)
}

// HelloTimeout is the time the hello watchdog is armed with.
const HelloTimeout = helloTimeout
