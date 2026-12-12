package httpapi

import (
	"encoding/json"
	"libreshelf/web"
	"net"
	"net/http"
	"os"
)

func localNetworkPeer(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err == nil && (ip.IsLoopback() || ip.IsPrivate())
}

// WithAndroidAPK публикует один настроенный установщик в локальной сети.
func WithAndroidAPK(next http.Handler, fileName string) http.Handler {
	if fileName == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != web.AndroidPackagePath && r.URL.Path != web.AndroidUpdatePath {
			next.ServeHTTP(w, r)
			return
		}
		if !localNetworkPeer(r) {
			http.Error(w, "Доступ разрешён только из локальной сети", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Недопустимый метод", http.StatusMethodNotAllowed)
			return
		}
		file, err := os.Open(fileName)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == web.AndroidUpdatePath {
			build, err := web.ReadAndroidPackage(fileName, info.Size())
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(build)
			}
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		w.Header().Set("Content-Disposition", `attachment; filename="LibreShelf-android.apk"`)
		http.ServeContent(w, r, "LibreShelf-android.apk", info.ModTime(), file)
	})
}
