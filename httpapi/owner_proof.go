package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"strings"

	"libreshelf/web"
)

// WithMobileOwnerProof публикует подтверждение ключа только на локальном HTTPS-сервере.
func WithMobileOwnerProof(next http.Handler, token, fingerprint string) http.Handler {
	secret, ok := web.DecodeMobileOwnerProofValue(token)
	spki, err := hex.DecodeString(fingerprint)
	if !ok || err != nil || len(spki) != sha256.Size {
		return next
	}
	pin := [sha256.Size]byte(spki)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != web.MobileOwnerProofPath {
			next.ServeHTTP(w, r)
			return
		}
		if r.TLS == nil || !localNetworkPeer(r) || !localNetworkHost(r.Host) || r.URL.RawPath != "" ||
			r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "Недопустимый метод", http.StatusMethodNotAllowed)
			return
		}
		encoded, found := strings.CutPrefix(r.URL.RawQuery, "nonce=")
		nonce, valid := web.DecodeMobileOwnerProofValue(encoded)
		if !found || !valid || r.ContentLength != 0 || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Cookie")) != 0 {
			http.Error(w, "Некорректный запрос подтверждения", http.StatusBadRequest)
			return
		}
		value := web.MobileOwnerProof(secret, nonce, pin)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, base64.RawURLEncoding.EncodeToString(value[:]))
	})
}

func localNetworkHost(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip.IsLoopback() || ip.IsPrivate()
}
