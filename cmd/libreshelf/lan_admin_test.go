package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestLANAdminCommandReadsOnlyStdin(t *testing.T) {
	for _, bad := range []string{"", "short", "test-admin-password\nagain", strings.Repeat("x", 514)} {
		var out bytes.Buffer
		if err := lanAdminPassword(nil, strings.NewReader(bad), &out, "en"); err == nil || out.Len() != 0 {
			t.Fatal("accepted invalid input")
		}
	}
	const password = "test-admin-password"
	var out bytes.Buffer
	if err := lanAdminPassword([]string{password}, strings.NewReader(password), &out, "en"); err == nil || strings.Contains(err.Error(), password) || out.Len() != 0 {
		t.Fatal("accepted password in argv")
	}
	if err := lanAdminPassword(nil, strings.NewReader(password+"\n"), &out, "en"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), password) || !strings.HasPrefix(out.String(), "pbkdf2-sha256$600000$") || strings.Count(out.String(), "\n") != 1 {
		t.Fatal("expected only a password hash on stdout")
	}
}
