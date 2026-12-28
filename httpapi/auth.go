package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"libreshelf/catalog"
)

const profileCookie = "libreshelf-profile"

type credentialsKey struct{}

type credentials struct {
	profile catalog.Profile
	token   string
	owner   bool
	secure  bool
	local   bool
}

func requestCredentials(r *http.Request) credentials {
	value, _ := r.Context().Value(credentialsKey{}).(credentials)
	return value
}

type profileThrottle struct {
	mu      sync.Mutex
	window  time.Time
	count   map[string]int
	working int
}

func (l *profileThrottle) acquire(r *http.Request) bool {
	now := time.Now()
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.window) >= time.Minute {
		l.window, l.count = now, map[string]int{}
	}
	if l.working >= 3 || l.count[peer] >= 12 || len(l.count) >= 1024 {
		return false
	}
	l.count[peer]++
	l.working++
	return true
}

func (l *profileThrottle) release() {
	l.mu.Lock()
	l.working--
	l.mu.Unlock()
}

func authError(w http.ResponseWriter, status int, code string, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	respond(w, map[string]string{"code": code, "error": err.Error()})
}

func (h *handler) authenticate(w http.ResponseWriter, r *http.Request, pattern string, local bool) (*http.Request, bool) {
	secure := r.TLS != nil || local
	auth := h.auth()
	deviceAdmin := pattern == deviceInviteRoute || pattern == deviceListRoute || pattern == deviceRevokeRoute
	isAuth := deviceAdmin || strings.HasPrefix(pattern, "POST /api/v1/auth/") || pattern == "GET /api/v1/auth/profile"
	anonymous := pattern == "POST /api/v1/auth/login" || pattern == "POST /api/v1/auth/register" || pattern == deviceRedeemRoute || pattern == deviceConnectRoute
	if isAuth && !secure {
		message := "для учётной записи откройте защищённый адрес HTTPS"
		if deviceAdmin || pattern == deviceRedeemRoute || pattern == deviceConnectRoute {
			message = "для подключения и управления устройствами откройте защищённый адрес HTTPS"
		}
		authError(w, http.StatusForbidden, "upgrade_required", errors.New(message))
		return r, false
	}
	identity := credentials{secure: secure, local: local}
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer && secure {
		if cookie, err := r.Cookie(profileCookie); err == nil {
			token = cookie.Value
		}
	}
	if auth.AllowRemote && bearer && len(auth.Token) >= 24 && subtle.ConstantTimeCompare([]byte(token), []byte(auth.Token)) == 1 {
		identity.owner = true
	} else if pattern == audioTrackRoute && auth.AllowRemote && r.Header.Get("Authorization") == "" && h.ownerAudioAllowed(r, auth.Token) {
		identity.owner = true
	} else if token != "" && secure {
		p, err := h.app.Catalog.SessionProfile(r.Context(), token)
		if err == nil {
			identity.token, identity.profile = token, p
		}
	} else if local && !auth.AllowRemote && r.Header.Get("Authorization") == "" {
		identity.owner = true
	}
	if identity.owner {
		identity.profile = catalog.Profile{ID: "owner", Nickname: "Владелец"}
	}
	if !identity.owner && identity.profile.ID == "" && !anonymous {
		http.Error(w, "Требуется вход в LibreShelf", http.StatusUnauthorized)
		return r, false
	}
	if pattern == "POST /api/v1/auth/invites" && !identity.owner {
		http.Error(w, "Приглашения выдаёт владелец библиотеки", http.StatusForbidden)
		return r, false
	}
	if deviceAdmin && !identity.owner {
		http.Error(w, "Устройствами управляет владелец библиотеки", http.StatusForbidden)
		return r, false
	}
	if isAuth && !anonymous && identity.owner && !deviceAdmin && pattern != "POST /api/v1/auth/invites" && pattern != "GET /api/v1/auth/profile" {
		http.Error(w, "Войдите в учётную запись", http.StatusForbidden)
		return r, false
	}
	if identity.profile.Device && strings.HasPrefix(pattern, "POST /api/v1/auth/totp/") {
		authError(w, http.StatusForbidden, "device_profile", errors.New("двухфакторная защита доступна для учётных записей"))
		return r, false
	}
	if strings.HasSuffix(pattern, "/ocr") && !secure {
		authError(w, http.StatusForbidden, "ocr_requires_secure", errors.New("распознавание PDF доступно в защищённом подключении"))
		return r, false
	}
	if pattern == releaseCheckRoute && (!identity.owner || !secure) {
		authError(w, http.StatusForbidden, "release_check_owner", errors.New("проверка обновлений доступна владельцу в защищённом подключении"))
		return r, false
	}
	lanPolicy := pattern == lanReaderPolicyGet || pattern == lanReaderPolicyPut
	if lanPolicy && (!identity.owner || !secure) {
		authError(w, http.StatusForbidden, "lan_reader_policy_owner", errors.New("гостевыми источниками управляет владелец в защищённом подключении"))
		return r, false
	}
	opdsPolicy := pattern == opdsPublicationGet || pattern == opdsPublicationPut || pattern == opdsPublicationDelete
	if opdsPolicy && (!identity.owner || !secure) {
		authError(w, http.StatusForbidden, "opds_publication_owner", errors.New("каталогом OPDS управляет владелец в защищённом подключении"))
		return r, false
	}
	voiceInstall := pattern == shtormInstallGet || pattern == shtormInstallPost || pattern == shtormInstallDelete
	if voiceInstall && (!identity.owner || !secure || h.mobile && r.TLS == nil) {
		authError(w, http.StatusForbidden, "narration_install_owner", errors.New("установка голосов доступна владельцу в защищённом подключении"))
		return r, false
	}
	if h.mobile && !isAuth && pattern != releaseCheckRoute && !lanPolicy && !opdsPolicy && !voiceInstall && !mobileRoute(pattern) {
		http.Error(w, "Это действие доступно на компьютере", http.StatusForbidden)
		return r, false
	}
	if identity.token != "" && !isAuth && !memberRoute(pattern) {
		http.Error(w, "Действие доступно владельцу библиотеки", http.StatusForbidden)
		return r, false
	}
	ctx := r.Context()
	if identity.token != "" {
		ctx = catalog.WithProfile(ctx, identity.profile.ID)
	}
	return r.WithContext(context.WithValue(ctx, credentialsKey{}, identity)), true
}

func memberRoute(pattern string) bool {
	if !mobileRoute(pattern) {
		return false
	}
	switch pattern {
	case audiobookFolderRoute, bookMetadataRoute, "PUT /api/v1/books/{id}/text-encoding", sourceINPXRoute, sourceINPXSettingRoute, sourceINPXDownloadRoute, sourceINPXEnrichRoute, sourceINPXCancelRoute, sourceComicAliasesRoute, sourceComicScanRoute:
		return false
	default:
		return true
	}
}

func writeProfileSession(w http.ResponseWriter, r *http.Request, session catalog.ProfileSession, cookie bool) {
	if cookie {
		http.SetCookie(w, &http.Cookie{Name: profileCookie, Value: session.Token, Path: "/", HttpOnly: true,
			Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: 180 * 24 * 60 * 60})
		session.Token = ""
	}
	respond(w, session)
}

func (h *handler) canRegisterFamily(r *http.Request) bool {
	return h.canRegisterClient(r, "android")
}

func (h *handler) canRegisterClient(r *http.Request, client string) bool {
	return h.mobile && r.TLS != nil && localNetworkPeer(r) && localNetworkHost(r.Host) &&
		len(r.Header.Values("X-LibreShelf-Client")) == 1 && r.Header.Get("X-LibreShelf-Client") == client &&
		len(r.Header.Values("Origin")) == 0 && len(r.Header.Values("Sec-Fetch-Site")) == 0 &&
		len(r.Header.Values("Cookie")) == 0 && len(r.Header.Values("Authorization")) == 0
}

func (h *handler) registerAuth(mux *http.ServeMux) {
	h.registerDeviceAuth(mux)
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Login    string `json:"login"`
			Password string `json:"password"`
			Code     string `json:"code"`
			Cookie   bool   `json:"cookie"`
		}
		if err := decode(w, r, &input); err != nil {
			failure(w, err)
			return
		}
		if !h.throttle.acquire(r) {
			profileThrottled(w)
			return
		}
		defer h.throttle.release()
		login := h.app.Catalog.LoginProfile
		if !input.Cookie && h.canRegisterFamily(r) {
			login = h.app.Catalog.LoginOrRegisterProfile
		}
		value, err := login(r.Context(), input.Login, input.Password, input.Code)
		if errors.Is(err, catalog.ErrProfileCredentials) || errors.Is(err, catalog.ErrProfileCodeRequired) {
			code := "invalid_credentials"
			if errors.Is(err, catalog.ErrProfileCodeRequired) {
				code = "totp_required"
			}
			authError(w, http.StatusUnauthorized, code, err)
			return
		}
		if errors.Is(err, catalog.ErrProfileRegistrationNickname) || errors.Is(err, catalog.ErrProfileRegistrationEmail) || errors.Is(err, catalog.ErrProfileRegistrationPassword) {
			authError(w, http.StatusBadRequest, "invalid_registration", err)
			return
		}
		if err != nil {
			profileUnavailable(w)
			return
		}
		writeProfileSession(w, r, value, input.Cookie)
	})
	mux.HandleFunc("POST /api/v1/auth/register", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Invite   string `json:"invite"`
			Nickname string `json:"nickname"`
			Email    string `json:"email"`
			Password string `json:"password"`
			Cookie   bool   `json:"cookie"`
		}
		if err := decode(w, r, &input); err != nil {
			failure(w, err)
			return
		}
		if !h.throttle.acquire(r) {
			profileThrottled(w)
			return
		}
		defer h.throttle.release()
		value, err := h.app.Catalog.RegisterProfile(r.Context(), input.Invite, input.Nickname, input.Email, input.Password)
		if err != nil {
			failure(w, err)
			return
		}
		writeProfileSession(w, r, value, input.Cookie)
	})
	mux.HandleFunc("POST /api/v1/auth/invites", func(w http.ResponseWriter, r *http.Request) {
		value, err := h.app.Catalog.CreateInvite(r.Context())
		result(w, value, err)
	})
	mux.HandleFunc("GET /api/v1/auth/profile", func(w http.ResponseWriter, r *http.Request) {
		respond(w, requestCredentials(r).profile)
	})
	mux.HandleFunc("POST /api/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if err := h.app.Catalog.CloseProfileSession(r.Context(), requestCredentials(r).token); err != nil {
			profileUnavailable(w)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: profileCookie, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		respond(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/v1/auth/totp/setup", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Password string `json:"password"`
		}
		if err := decode(w, r, &input); err != nil {
			failure(w, err)
			return
		}
		if !h.throttle.acquire(r) {
			profileThrottled(w)
			return
		}
		defer h.throttle.release()
		value, err := h.app.Catalog.BeginProfileTOTP(r.Context(), input.Password)
		result(w, value, err)
	})
	for _, setting := range []struct {
		pattern string
		enable  bool
	}{
		{"POST /api/v1/auth/totp/enable", true},
		{"POST /api/v1/auth/totp/disable", false},
	} {
		mux.HandleFunc(setting.pattern, func(w http.ResponseWriter, r *http.Request) {
			var input struct {
				Password string `json:"password"`
				Code     string `json:"code"`
			}
			if err := decode(w, r, &input); err != nil {
				failure(w, err)
				return
			}
			if !h.throttle.acquire(r) {
				profileThrottled(w)
				return
			}
			defer h.throttle.release()
			err := h.app.Catalog.SetProfileTOTP(r.Context(), setting.enable, input.Password, input.Code, requestCredentials(r).token)
			result(w, map[string]bool{"ok": true}, err)
		})
	}
}

func profileThrottled(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	authError(w, http.StatusTooManyRequests, "too_many_attempts", errors.New("слишком много попыток входа, подождите минуту"))
}

func profileUnavailable(w http.ResponseWriter) {
	authError(w, http.StatusServiceUnavailable, "auth_unavailable", errors.New("служба входа временно недоступна"))
}
