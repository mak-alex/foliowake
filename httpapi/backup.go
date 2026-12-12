package httpapi

import (
	"errors"
	"io"
	"libreshelf/service"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (h *handler) downloadBackup(w http.ResponseWriter, r *http.Request) {
	file, err := os.CreateTemp("", "libreshelf-backup-*.json")
	if err != nil {
		failure(w, err)
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err = h.app.WriteBackup(r.Context(), file); err != nil {
		failure(w, err)
		return
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="libreshelf-backup.json"`)
	_, _ = io.Copy(w, file)
}

func (h *handler) uploadBackup(w http.ResponseWriter, r *http.Request) {
	restore := r.URL.Path == "/api/v1/backup/restore"
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	local := net.ParseIP(peer).IsLoopback()
	if restore && !local {
		http.Error(w, "Восстановление в локальный каталог доступно только на этом компьютере", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, service.MaxBackupBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		failure(w, err)
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, _, err := r.FormFile("backup")
	if err != nil {
		failure(w, err)
		return
	}
	defer file.Close()
	target := strings.TrimSpace(r.FormValue("target"))
	if (restore || target != "") && !filepath.IsAbs(target) {
		failure(w, errors.New("укажите абсолютный путь профиля"))
		return
	}
	if !restore {
		if target != "" {
			if !local {
				http.Error(w, "Проверка локального профиля доступна только на этом компьютере", http.StatusForbidden)
				return
			}
			preview, err := service.PreviewBackup(r.Context(), file, target)
			result(w, preview, err)
			return
		}
		summary, err := service.InspectBackup(r.Context(), file)
		result(w, summary, err)
		return
	}
	mode := service.RestoreMode(r.FormValue("mode"))
	if mode != "" && mode != "new" {
		preview, err := service.RestoreBackupToProfile(r.Context(), file, target, mode)
		result(w, preview, err)
		return
	}
	summary, err := service.RestoreBackup(r.Context(), file, target)
	result(w, summary, err)
}
