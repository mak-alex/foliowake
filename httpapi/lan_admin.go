package httpapi

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	lanAdminSessionPath = "/api/v1/lan-admin/session"
	lanAdminHeader      = "X-LibreShelf-LAN-Admin"
	lanAdminCookie      = "foliowake-lan-admin"
	lanAdminLifetime    = 15 * time.Minute
	lanAdminHashPrefix  = "pbkdf2-sha256$600000$"
)

// LANAdminPassword хранит только соль и проверочное значение, без прав владельца.
type LANAdminPassword struct {
	salt   [16]byte
	digest [sha256.Size]byte
}

func deriveLANPassword(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 600000, sha256.Size)
}

// HashLANAdminPassword формирует закрытый файл мастера DSM. Параметры совпадают
// с профилями библиотеки, но пароль, соль и сеансы полностью независимы.
func HashLANAdminPassword(password string) (string, error) {
	n := utf8.RuneCountInString(password)
	if n < 12 || n > 128 || !utf8.ValidString(password) ||
		strings.TrimSpace(password) != password || strings.IndexFunc(password, unicode.IsControl) >= 0 {
		return "", errors.New("нужен пароль из 12–128 символов без управляющих символов и пробелов по краям")
	}
	var salt [16]byte
	rand.Read(salt[:])
	digest, err := deriveLANPassword(password, salt[:])
	if err != nil {
		return "", err
	}
	return lanAdminHashPrefix + hex.EncodeToString(salt[:]) + "$" + hex.EncodeToString(digest), nil
}

// LoadLANAdminPassword не принимает открытый текст, ссылки и общедоступные файлы.
func LoadLANAdminPassword(path string) (*LANAdminPassword, error) {
	invalid := errors.New("недоступен закрытый файл пароля администратора локальной сети")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) || current.Mode().Perm()&0077 != 0 {
		return nil, invalid
	}
	raw, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return nil, invalid
	}
	rest, ok := strings.CutPrefix(strings.TrimSuffix(string(raw), "\n"), lanAdminHashPrefix)
	if !ok {
		return nil, invalid
	}
	salt, digest, ok := strings.Cut(rest, "$")
	var result LANAdminPassword
	if !ok || len(salt) != 2*len(result.salt) || len(digest) != 2*len(result.digest) {
		return nil, invalid
	}
	if _, err := hex.Decode(result.salt[:], []byte(salt)); err != nil {
		return nil, invalid
	}
	if _, err := hex.Decode(result.digest[:], []byte(digest)); err != nil {
		return nil, invalid
	}
	return &result, nil
}

type lanAdminSession struct {
	peer    netip.Addr
	expires time.Time
}

// Только для отдельного HTTP-слушателя DSM. Новая служба не наследует сеансы.
type lanAdmin struct {
	password              LANAdminPassword
	loginLimit, opdsLimit profileThrottle
	mu                    sync.Mutex
	sessions              map[[sha256.Size]byte]lanAdminSession
}

func (a *lanAdmin) register(mux *http.ServeMux, h *handler) {
	for _, method := range []string{"GET", "POST", "DELETE"} {
		mux.HandleFunc(method+" "+lanAdminSessionPath, a.guard(a.session))
	}
	for _, pattern := range []string{lanReaderPolicyGet, lanReaderPolicyPut} {
		mux.HandleFunc(pattern, a.guard(h.lanReaderPolicy))
	}
	for _, pattern := range []string{opdsPublicationGet, opdsPublicationPut, opdsPublicationDelete} {
		mux.HandleFunc(pattern, a.guard(h.opdsPublication))
	}
	h.registerOPDSFeeds(mux, h.requireLANOPDS)
}

func (a *lanAdmin) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Cookie")
		// Внешний фильтр LAN уже проверил подсеть, точный Host и заголовки
		// прокси. Управление дополнительно требует браузер того же origin.
		changing := r.Method != http.MethodGet && r.Method != http.MethodHead
		if len(r.Header.Values("Authorization")) != 0 || r.URL.RawQuery != "" ||
			len(r.Header.Values("X-LibreShelf-Client")) != 1 || r.Header.Get("X-LibreShelf-Client") != "web" ||
			(changing && r.Header.Get("Origin") != "http://"+r.Host) {
			http.Error(w, "Недопустимый запрос локальных настроек", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || contentType != "application/json" {
				http.Error(w, "Ожидался JSON", http.StatusUnsupportedMediaType)
				return
			}
			var limit int64 = 32 << 10
			if r.Method == http.MethodPost {
				limit = 2048
			}
			if r.ContentLength > limit {
				http.Error(w, "Запрос слишком большой", http.StatusRequestEntityTooLarge)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		if r.URL.Path != lanAdminSessionPath && a.remaining(r, false) <= 0 {
			authError(w, http.StatusUnauthorized, "lan_admin_required", errors.New("войдите как администратор локальной сети"))
			return
		}
		next(w, r)
	}
}

// Срок считается от входа. Повторные запросы браузера не продлевают его.
func (a *lanAdmin) remaining(r *http.Request, revoke bool) time.Duration {
	cookies := r.CookiesNamed(lanAdminCookie)
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || len(cookies) != 1 {
		return 0
	}
	key := sha256.Sum256([]byte(cookies[0].Value))
	a.mu.Lock()
	defer a.mu.Unlock()
	session, ok := a.sessions[key]
	if !ok || peer.Addr() != session.peer {
		return 0
	}
	left := time.Until(session.expires)
	if revoke || left <= 0 {
		delete(a.sessions, key)
		return 0
	}
	return left
}

func (a *lanAdmin) issue(peer netip.Addr) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for id, session := range a.sessions {
		if !now.Before(session.expires) {
			delete(a.sessions, id)
		}
	}
	if len(a.sessions) >= 32 {
		return ""
	}
	token := rand.Text()
	a.sessions[sha256.Sum256([]byte(token))] = lanAdminSession{peer, now.Add(lanAdminLifetime)}
	return token
}

// Не считаем каждую обложку и загрузку попыткой входа. После серии
// ошибочных паролей проверка новых значений ждёт следующего окна.
func (a *lanAdmin) opdsBlocked(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return true
	}
	limit := &a.opdsLimit
	limit.mu.Lock()
	defer limit.mu.Unlock()
	return time.Since(limit.window) < time.Minute && limit.count[peer.Addr().String()] >= 12
}

func lanSlowDown(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	authError(w, http.StatusTooManyRequests, "lan_admin_throttled", errors.New("слишком много попыток. Повторите через минуту"))
}

func (a *lanAdmin) session(w http.ResponseWriter, r *http.Request) {
	cookie := &http.Cookie{Name: lanAdminCookie, Path: "/api/v1/", HttpOnly: true, SameSite: http.SameSiteStrictMode}
	var left time.Duration
	switch r.Method {
	case http.MethodPost:
		var input struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := decode(w, r, &input); err != nil || len(input.Password) > 512 {
			http.Error(w, "Некорректный запрос входа", http.StatusBadRequest)
			return
		}
		if !a.loginLimit.acquire(r) {
			lanSlowDown(w)
			return
		}
		defer a.loginLimit.release()
		digest, err := deriveLANPassword(input.Password, a.password.salt[:])
		if err != nil || subtle.ConstantTimeCompare(digest, a.password.digest[:]) != 1 || input.Username != "admin" {
			authError(w, http.StatusUnauthorized, "lan_admin_credentials", errors.New("неверное имя или пароль"))
			return
		}
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			http.Error(w, "Недопустимый адрес", http.StatusForbidden)
			return
		}
		a.remaining(r, true)
		cookie.Value = a.issue(peer.Addr())
		if cookie.Value == "" {
			lanSlowDown(w)
			return
		}
		cookie.MaxAge = int(lanAdminLifetime.Seconds())
		http.SetCookie(w, cookie)
		left = lanAdminLifetime
	case http.MethodDelete:
		a.remaining(r, true)
		cookie.MaxAge = -1
		http.SetCookie(w, cookie)
	default:
		left = a.remaining(r, false)
	}
	respond(w, map[string]any{"active": left > 0, "remaining_seconds": int(left / time.Second)})
}
