package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

func openCatalogBrowser(ctx context.Context, url string) {
	opener := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		opener = "open"
	case "windows":
		opener = "explorer.exe"
	}
	if err := exec.CommandContext(ctx, opener, url).Run(); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "Откройте адрес в браузере:", url)
	}
}
