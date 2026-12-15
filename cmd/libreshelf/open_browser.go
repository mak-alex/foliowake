package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

func openCatalogBrowser(ctx context.Context, url string, language cliLanguage) {
	tr := language.tr
	opener := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		opener = "open"
	case "windows":
		opener = "explorer.exe"
	}
	if err := exec.CommandContext(ctx, opener, url).Run(); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, tr(
			"Откройте адрес в браузере:",
			"Open this address in a browser:",
			"Осы мекенжайды браузерде ашыңыз:",
		), url)
	}
}
