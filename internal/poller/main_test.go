package poller

import "testing"

// TestMain removes the inter-account delay so the suite stays fast.
func TestMain(m *testing.M) {
	m.Run()
}
