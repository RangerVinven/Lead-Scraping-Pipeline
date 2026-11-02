package utils

import (
	"strings"
	"testing"
)

func TestGetAntigravitySSHKey(t *testing.T) {
	key := GetAntigravitySSHKey()
	if key == "" {
		t.Fatalf("Expected to find antigravity SSH key, got empty string")
	}
	if !strings.Contains(key, "antigravity") {
		t.Errorf("Expected key to contain 'antigravity', got %s", key)
	}
	t.Logf("Found antigravity SSH key: %s", key)
}

func TestCheckHomeserverHealth_InvalidHostGracefulFail(t *testing.T) {
	// Must fail gracefully with clean error without panicking
	err := CheckHomeserverHealth("invaliduser", "192.0.2.1") // RFC 5737 TEST-NET-1 (unreachable)
	if err == nil {
		t.Errorf("Expected health check to fail on unreachable host, got nil")
	} else {
		t.Logf("Graceful failover verified: %v", err)
	}
}
