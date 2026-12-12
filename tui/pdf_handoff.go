package tui

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func (m *model) showPageHandoff() {
	if m.document == nil || !m.document.Capabilities.FixedLayout || m.document.Capabilities.Text {
		return
	}
	if !m.document.Capabilities.PageRendering {
		m.toast("Для графического просмотра настройте Poppler", true)
		return
	}
	quote := func(path string) string { return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'" }
	data := quote(m.app.DataDir)
	configPath := m.app.Settings.Path()
	if absolute, err := filepath.Abs(configPath); err == nil {
		configPath = absolute
	}
	config := ""
	if configPath != filepath.Join(m.app.DataDir, "settings.json") {
		config = " --config " + quote(configPath)
	}
	physical := strconv.Itoa(m.chapter + 1)
	const address = "127.0.0.1:7410"
	query := url.Values{"book": {m.session.BookID}, "page": {physical}}
	link := "http://" + address + "/?" + query.Encode()
	desktop := "libreshelf-desktop"
	if runtime.GOOS == "darwin" {
		desktop = "open -n -a Foliowake --args"
	}
	m.dialog = &dialog{kind: "help", title: "Графический просмотр " + strings.ToUpper(m.document.Format) + " · страница " + physical, help: strings.Join([]string{
		"Завершите TUI (Ctrl+Q), чтобы освободить каталог данных.",
		"",
		"Для установленного Foliowake в macOS/Linux:",
		desktop + " --data-dir " + data + config + " --book-id " + m.session.BookID + " --page " + physical,
		"",
		"Для просмотра в браузере запустите сервер и откройте ссылку:",
		"libreshelf serve --data " + data + config + " --addr " + address,
		link,
	}, "\n")}
	m.dirty = true
}
