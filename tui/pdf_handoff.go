package tui

import (
	"fmt"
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
		m.toast(m.tr("Для графического просмотра настройте Poppler", "Configure Poppler to view page images", "Бет суреттерін көру үшін Poppler баптаңыз"), true)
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
	m.dialog = &dialog{kind: "help", title: fmt.Sprintf(m.tr("Графический просмотр %s · страница %s", "View %s page image · page %s", "%s бетінің суретін көру · %s-бет"), strings.ToUpper(m.document.Format), physical), help: strings.Join([]string{
		m.tr("Завершите TUI (Ctrl+Q), чтобы освободить каталог данных.", "Quit the TUI (Ctrl+Q) to release the data directory.", "Деректер қалтасын босату үшін TUI қолданбасын жабыңыз (Ctrl+Q)."),
		"",
		m.tr("Для установленного Foliowake в macOS/Linux:", "For Foliowake installed on macOS/Linux:", "macOS/Linux жүйесінде орнатылған Foliowake үшін:"),
		desktop + " --data-dir " + data + config + " --book-id " + m.session.BookID + " --page " + physical,
		"",
		m.tr("Для просмотра в браузере запустите сервер и откройте ссылку:", "To view in the browser, start the server and open the link:", "Браузерде көру үшін серверді іске қосып, сілтемені ашыңыз:"),
		"libreshelf serve --data " + data + config + " --addr " + address,
		link,
	}, "\n")}
	m.dirty = true
}
