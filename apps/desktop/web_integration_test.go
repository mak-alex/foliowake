package main

import (
	"context"
	"libreshelf/httpapi"
	"libreshelf/service"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestWebWithBackend проверяет DOM-команды на отдельной настоящей библиотеке.
// Проверка запускается явно, поскольку её среда требует Node.js и jsdom.
func TestWebWithBackend(t *testing.T) {
	if os.Getenv("LIBRESHELF_WEB_LIVE_TEST") != "1" {
		t.Skip("set LIBRESHELF_WEB_LIVE_TEST=1 after npm ci in web")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	server := httptest.NewServer(httpapi.New(app))
	defer server.Close()
	command := exec.CommandContext(ctx, "node", "../../web/test/live-smoke.mjs", server.URL)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("frontend/backend integration: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}
