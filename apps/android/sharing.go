package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/skip2/go-qrcode"
	"libreshelf-android/internal/platformandroid"
	"libreshelf/web"
)

const androidAPKType = "application/vnd.android.package-archive"
const appShareURL = "https://mak-alex.github.io/foliowake/?lang=auto"

type shareRequest struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	Invitation string `json:"invitation"`
}

type shareLink struct {
	URL  string `json:"url"`
	QR   string `json:"qr"`
	Hint string `json:"hint,omitempty"`
	APK  string `json:"apk,omitempty"`
	code int64
}

func (s *readerSession) share(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input shareRequest
	var clientName string
	valid := false
	if r.Method == http.MethodPost {
		client := r.Header.Values("X-LibreShelf-Client")
		if len(client) != 1 || client[0] != "web" && client[0] != "android" {
			offlineError(w, http.StatusForbidden, "invalid_client", "Действие доступно только в LibreShelf")
			return
		}
		clientName = client[0]
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		valid = r.URL.RawQuery == "" && decoder.Decode(&input) == nil && decoder.Decode(new(any)) == io.EOF
	} else if len(r.URL.RawQuery) <= 160 {
		query, err := url.ParseQuery(r.URL.RawQuery)
		input = shareRequest{Kind: query.Get("kind"), ID: query.Get("id")}
		valid = err == nil && len(query["kind"]) == 1 && len(query["id"]) <= 1 && len(query) <= 1+len(query["id"])
	}
	device := r.Method == http.MethodPost && input.Kind == "device" && input.ID == ""
	bookZIP := input.Kind == "book-zip"
	bookFile := clientName == "android" && (input.Kind == "book-file" || bookZIP) && input.Invitation == "" && validBookID(input.ID)
	ordinary := input.Invitation == "" && ((input.Kind == "app" || input.Kind == "apk") && input.ID == "" || input.Kind == "book" && validBookID(input.ID))
	if !valid || !device && !ordinary && !bookFile {
		offlineError(w, http.StatusBadRequest, "invalid_request", "Не удалось определить, чем поделиться")
		return
	}
	if input.Kind != "app" && !bookFile && (s.pair.origin == nil || !s.online.Load()) {
		offlineError(w, http.StatusServiceUnavailable, "offline", "Подключитесь к домашнему серверу LibreShelf, чтобы поделиться ссылкой")
		return
	}
	timeout := 6 * time.Second
	if bookZIP {
		timeout = 45 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	if bookFile {
		s.shareBookFile(ctx, w, input.ID, bookZIP, platformandroid.ShareBookFile)
		return
	}
	if device {
		s.shareDeviceInvitation(ctx, w, input.Invitation)
		return
	}
	target, status, err := s.shareDestination(ctx, input)
	if err != nil {
		offlineError(w, status, "share_unavailable", err.Error())
		return
	}
	if r.Method == http.MethodPost {
		if err := platformandroid.ShareURL(ctx, target.URL, string(s.nativeAndroidLanguage())); err != nil {
			offlineError(w, http.StatusServiceUnavailable, "share_unavailable", "Не удалось открыть меню Android. Скопируйте ссылку вручную")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeShareQR(w, target)
}

func (s *readerSession) shareBookFile(ctx context.Context, w http.ResponseWriter, id string, archive bool, shareFile func(context.Context, string, string, string) error) {
	item, filename, name := s.local.bookFileForSharing(id)
	if filename == "" {
		offlineError(w, http.StatusNotFound, "book_not_local", "Файл книги ещё не сохранён на устройстве")
		return
	}
	if archive && !zipShareFormat(item.Record.Format) {
		offlineError(w, http.StatusBadRequest, "invalid_request", "Для этой книги доступна обычная отправка файла")
		return
	}
	var temporary string
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if archive && !strings.EqualFold(extension, ".zip") {
		for len(stem)+len(extension) > 240 {
			_, size := utf8.DecodeLastRuneInString(stem)
			stem = stem[:len(stem)-size]
		}
		cache, err := os.UserCacheDir()
		if err == nil {
			temporary, err = packageShareZIP(ctx, cache, filename, stem+extension)
		}
		if err != nil {
			offlineError(w, http.StatusServiceUnavailable, "share_unavailable", "Не удалось подготовить ZIP. Проверьте свободное место на устройстве")
			return
		}
		filename, extension = temporary, extension+".zip"
	}
	if err := shareFile(ctx, filename, stem+extension, string(s.nativeAndroidLanguage())); err != nil {
		if temporary != "" {
			_ = os.Remove(temporary)
		}
		offlineError(w, http.StatusServiceUnavailable, "share_unavailable", "Не удалось открыть меню отправки книги на Android")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (l *localLibrary) bookFileForSharing(id string) (localBook, string, string) {
	l.mu.Lock()
	item := l.books[id]
	filename := l.localPath(item)
	if filename == "" {
		for _, saved := range l.books {
			if saved.RemoteID != id {
				continue
			}
			if path := l.localPath(saved); path != "" {
				item, filename = saved, path
				break
			}
		}
	}
	l.mu.Unlock()
	if filename == "" {
		return localBook{}, "", ""
	}
	name := filepath.Base(strings.ReplaceAll(item.ImportName, "\\", "/"))
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if handler, err := l.formats.ForPath(name); err != nil || handler.ID() != item.Record.Format {
		stem, extension = item.Record.Metadata.Title, "."+item.Record.Format
	}
	stem = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune("/\\:*?\"<>|", r) {
			return '_'
		}
		return r
	}, stem)
	runes := []rune(stem)
	stem = strings.Trim(string(runes[:min(100, len(runes))]), ". ")
	if stem == "" {
		stem = "Книга"
	}
	return item, filename, stem + extension
}

func writeShareQR(w http.ResponseWriter, target shareLink) {
	qr, err := shareQRImage(target.URL)
	if err != nil {
		offlineError(w, http.StatusInternalServerError, "qr_unavailable", "Не удалось создать QR-код")
		return
	}
	target.QR = qr
	offlineJSON(w, http.StatusOK, target)
}

func shareQRImage(link string) (string, error) {
	image, err := qrcode.Encode(link, qrcode.Medium, 256)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(image), nil
}

func (s *readerSession) canInviteDevice() bool {
	if s.pair.origin == nil || s.pair.accountID != "" || s.pair.device || !validToken(s.pair.token) {
		return false
	}
	if s.pair.origin.Scheme == "http" {
		_, valid := web.DecodeMobileOwnerProofValue(s.pair.token)
		return valid
	}
	return s.pair.origin.Scheme == "https" && validFingerprint(s.pair.pin)
}

func (s *readerSession) shareDeviceInvitation(ctx context.Context, w http.ResponseWriter, invitation string) {
	if !s.canInviteDevice() {
		offlineError(w, http.StatusForbidden, "owner_required", "Подключитесь по защищённому QR владельца в настройках LibreShelf на компьютере")
		return
	}
	owner, ownerClient, err := s.secureShareOwner(ctx)
	if err != nil {
		offlineError(w, http.StatusBadGateway, "share_unavailable", "Не удалось подтвердить домашний сервер. Обновите сервер LibreShelf и повторите приглашение")
		return
	}
	if ownerClient != s.client {
		defer ownerClient.CloseIdleConnections()
	}
	server := owner.origin.String()
	base := owner.ownerHTTPOrigin()
	if s.pair.origin.Scheme == "http" {
		base = s.pair.origin.String()
	}
	if invitation != "" {
		p, err := parseDeviceInvitation(invitation)
		if err != nil || invitation != web.AndroidDeviceLink(server, owner.pin, p.invite) &&
			invitation != web.AndroidDeviceInviteURL(base, server, owner.pin, p.invite) {
			offlineError(w, http.StatusBadRequest, "invalid_request", "Приглашение не относится к подключённому серверу")
			return
		}
	}
	var apk string
	if target, _, err := s.shareDestination(ctx, shareRequest{Kind: "apk"}); err == nil && target.code >= web.AndroidDeviceInviteMinCode {
		apk = target.URL
	}
	if invitation != "" {
		if err := platformandroid.ShareDeviceInvitation(ctx, invitation, apk, string(s.nativeAndroidLanguage())); err != nil {
			offlineError(w, http.StatusServiceUnavailable, "share_unavailable", "Не удалось открыть меню Android. Скопируйте приглашение вручную")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/api/v1/auth/device-invites", strings.NewReader("{}"))
	if err != nil {
		offlineError(w, http.StatusBadGateway, "share_unavailable", "Не удалось подготовить приглашение")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-LibreShelf-Client", "android")
	req.Header.Set("Authorization", "Bearer "+owner.token)
	client := *ownerClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		offlineError(w, http.StatusBadGateway, "share_unavailable", "Домашний сервер недоступен")
		return
	}
	defer response.Body.Close()
	var grant struct{ Invite string }
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&grant) != nil || !validDeviceInviteCode(grant.Invite) {
		offlineError(w, http.StatusBadGateway, "share_unavailable", "Сервер не выдал приглашение. Проверьте подключение владельца и версию сервера")
		return
	}
	if target, err := url.Parse(apk); err == nil && target.Scheme == "http" && target.Host != "" {
		base = (&url.URL{Scheme: target.Scheme, Host: target.Host}).String()
	}
	link := web.AndroidDeviceInviteURL(base, server, owner.pin, grant.Invite)
	if link == "" || !supportsDeviceInvitationPage(ctx, &client, link) {
		link = web.AndroidDeviceLink(server, owner.pin, grant.Invite)
	}
	writeShareQR(w, shareLink{URL: link, APK: apk})
}

func supportsDeviceInvitationPage(ctx context.Context, client *http.Client, link string) bool {
	page, err := url.Parse(link)
	if err != nil {
		return false
	}
	page.Fragment, page.RawFragment = "", ""
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, page.String(), nil)
	if err != nil {
		return false
	}
	clientWithoutCookies := *client
	clientWithoutCookies.Jar = nil
	response, err := clientWithoutCookies.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusOK && response.Header.Get("X-LibreShelf-Invitation") == "1"
}

func validDeviceInviteCode(code string) bool {
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(code)
	return len(code) == 43 && len(decoded) == 32 && err == nil
}

func (s *readerSession) shareDestination(ctx context.Context, input shareRequest) (shareLink, int, error) {
	if input.Kind == "app" {
		return shareLink{URL: appShareURL}, http.StatusOK, nil
	}
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	target := url.URL{Scheme: s.pair.origin.Scheme, Host: s.pair.origin.Host}
	if input.Kind == "book" {
		id := input.ID
		if stored, ok := s.local.get(id); ok {
			id = stored.remoteID()
			if !validBookID(id) {
				return shareLink{}, http.StatusConflict, errors.New("Книга пока хранится только на этом устройстве. Дождитесь синхронизации с сервером")
			}
		}
		request, err := s.newRequest(ctx, http.MethodHead, "/api/v1/books/"+id, "", nil)
		if err != nil {
			return shareLink{}, http.StatusBadGateway, errors.New("Домашний сервер недоступен")
		}
		reply, err := client.Do(request)
		if err != nil {
			return shareLink{}, http.StatusBadGateway, errors.New("Домашний сервер недоступен")
		}
		reply.Body.Close()
		switch reply.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return shareLink{}, http.StatusForbidden, errors.New("Проверьте вход в LibreShelf в настройках сервера")
		case http.StatusNotFound:
			return shareLink{}, http.StatusNotFound, errors.New("Книга недоступна в домашней библиотеке")
		case http.StatusOK:
			target.Path, target.RawQuery = "/", url.Values{"book": {id}}.Encode()
			return shareLink{URL: target.String(), Hint: "Книга откроется у читателя с доступом к ней на домашнем сервере"}, http.StatusOK, nil
		default:
			return shareLink{}, http.StatusBadGateway, errors.New("Не удалось проверить книгу на домашнем сервере")
		}
	}

	published, err := shareAPKBuild(ctx, &client, target)
	if err != nil {
		var networkError *url.Error
		if errors.As(err, &networkError) {
			return shareLink{}, http.StatusBadGateway, errors.New("Домашний сервер недоступен")
		}
		return shareLink{}, http.StatusNotFound, errors.New("На домашнем сервере пока нет доступного APK")
	}
	hint := "Откройте ссылку в браузере на устройстве в той же сети"
	if target.Scheme == "https" {
		if port, err := strconv.Atoi(target.Port()); err == nil && port > 1 {
			companion := url.URL{Scheme: "http", Host: net.JoinHostPort(target.Hostname(), strconv.Itoa(port-1))}
			probe, cancel := context.WithTimeout(ctx, 1400*time.Millisecond)
			alternative, err := shareAPKBuild(probe, &client, companion)
			cancel()
			if err == nil && alternative.Code == published.Code && alternative.Size == published.Size && strings.EqualFold(alternative.SHA256, published.SHA256) {
				target = companion
			}
		}
		if target.Scheme == "https" {
			hint = "Откройте ссылку в той же сети. Браузеру может понадобиться доверить сертификат домашнего сервера"
		}
	}
	target.Path = web.AndroidPackagePath
	return shareLink{URL: target.String(), Hint: hint, code: published.Code}, http.StatusOK, nil
}

// shareAPKBuild проверяет анонимное скачивание с выбранного адреса.
func shareAPKBuild(ctx context.Context, client *http.Client, target url.URL) (web.AndroidPackage, error) {
	var build web.AndroidPackage
	target.Path = web.AndroidUpdatePath
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return build, err
	}
	reply, err := client.Do(request)
	if err != nil {
		return build, err
	}
	ok := reply.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(reply.Body, 4096)).Decode(&build) == nil && build.Valid()
	reply.Body.Close()
	if !ok {
		return build, errors.New("неверный манифест APK")
	}
	target.Path = web.AndroidPackagePath
	request, err = http.NewRequestWithContext(ctx, http.MethodHead, target.String(), nil)
	if err != nil {
		return build, err
	}
	reply, err = client.Do(request)
	if err != nil {
		return build, err
	}
	reply.Body.Close()
	if reply.StatusCode != http.StatusOK || reply.ContentLength != build.Size || reply.Header.Get("Content-Type") != androidAPKType {
		return build, errors.New("установщик недоступен")
	}
	return build, nil
}
