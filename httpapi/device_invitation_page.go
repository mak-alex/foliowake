package httpapi

import (
	"embed"
	"net"
	"net/http"
	"strings"

	"libreshelf/web"
)

//go:embed device_invitation/*
var deviceInvitationAssets embed.FS

func deviceInvitationPage(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	ip := net.ParseIP(host)
	if ip.To4() == nil || !ip.IsPrivate() || ip.String() != host {
		http.Error(w, "Доступ разрешён только из локальной сети", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Недопустимый метод", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" || r.URL.RawPath != "" {
		http.Error(w, "Некорректный адрес приглашения", http.StatusBadRequest)
		return
	}
	suffix := strings.TrimPrefix(r.URL.Path, web.AndroidDeviceInvitationPath)
	contentType := "text/html; charset=utf-8"
	switch suffix {
	case "":
		suffix = ".html"
	case ".css":
		contentType = "text/css; charset=utf-8"
	case ".js":
		contentType = "text/javascript; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	data, err := deviceInvitationAssets.ReadFile("device_invitation/device" + suffix)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-LibreShelf-Invitation", "1")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}
