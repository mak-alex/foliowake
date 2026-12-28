package mobilehost

import (
	"libreshelf/httpapi"
	"testing"
)

func TestLANAdminRequiresExplicitLANListener(t *testing.T) {
	for _, cfg := range []struct {
		address string
		port    int
		enabled bool
	}{
		{"192.168.0.14", 17410, false},
		{"192.168.0.14", 7410, true},
		{"0.0.0.0", 17410, true},
		{"127.0.0.1", 17410, true},
	} {
		server := New(t.Context(), nil, "", nil)
		if _, err := server.StartWithLANAdmin(cfg.address, cfg.port, cfg.enabled, &httpapi.LANAdminPassword{}); err == nil || server.active != nil {
			t.Fatalf("admin listener accepted %#v", cfg)
		}
	}
}
