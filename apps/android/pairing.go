package main

import (
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

type pairing struct {
	origin         *url.URL
	token          string
	pin            string
	invite         string
	accountID      string
	device         bool
	ownerHTTPCache bool
	cacheOrigin    string
	book           string
	page           int
}

func (p pairing) ownerHTTPOrigin() string {
	if p.origin == nil || p.origin.Scheme != "https" || p.accountID != "" || p.device || !validFingerprint(p.pin) {
		return ""
	}
	port, err := strconv.Atoi(p.origin.Port())
	if err != nil || port < 2 {
		return ""
	}
	return "http://" + net.JoinHostPort(p.origin.Hostname(), strconv.Itoa(port-1))
}

func (p pairing) storageOrigin() string {
	if p.cacheOrigin != "" {
		return p.cacheOrigin
	}
	if p.ownerHTTPCache {
		if previous := p.ownerHTTPOrigin(); previous != "" {
			return previous
		}
	}
	return p.origin.String()
}

// keepConnectionCache сохраняет каталог при повторном входе и переходе владельца на HTTPS.
func (p *pairing) keepConnectionCache(previous pairing) {
	if previous.cacheOrigin != "" && previous.origin != nil && p.origin != nil && previous.origin.String() == p.origin.String() &&
		previous.pin == p.pin && previous.accountID == p.accountID && previous.device == p.device &&
		(p.accountID != "" || previous.token == p.token) {
		p.cacheOrigin = previous.cacheOrigin
		return
	}
	if previous.origin == nil || previous.accountID != "" || previous.device ||
		!validToken(previous.token) || previous.token != p.token {
		return
	}
	httpOrigin := p.ownerHTTPOrigin()
	if httpOrigin == "" {
		return
	}
	p.ownerHTTPCache = previous.origin.String() == httpOrigin ||
		previous.ownerHTTPCache && previous.origin.String() == p.origin.String() && previous.pin == p.pin
}

// accountSetupAddress подставляет соседний HTTPS-порт сохранённого HTTP-адреса.
func accountSetupAddress(origin *url.URL) string {
	if origin == nil {
		return ""
	}
	secure := *origin
	if secure.Scheme == "http" {
		port, err := strconv.Atoi(secure.Port())
		if err == nil && port > 0 && port < 65535 {
			secure.Scheme = "https"
			secure.Host = net.JoinHostPort(secure.Hostname(), strconv.Itoa(port+1))
		}
	}
	return secure.String()
}

func parsePairing(address, token string) (pairing, error) {
	address = strings.TrimSpace(address)
	if address == "" || len(address) > 512 {
		return pairing{}, errors.New("Введите адрес сервера из настроек LibreShelf")
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.User != nil || u.Opaque != "" || u.Path != "" && u.Path != "/" ||
		u.RawPath != "" || u.Scheme != "http" && u.Scheme != "https" {
		return pairing{}, errors.New("Нужен адрес LibreShelf в локальной сети, например 192.168.1.12:19560")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return pairing{}, errors.New("Введите частный IPv4-адрес из настроек сервера LibreShelf")
	}
	port := u.Port()
	if port == "" {
		if strings.HasSuffix(u.Host, ":") {
			return pairing{}, errors.New("Номер порта отсутствует")
		}
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return pairing{}, errors.New("Порт должен быть от 1 до 65535")
	}
	result := pairing{origin: &url.URL{Scheme: u.Scheme, Host: net.JoinHostPort(ip.String(), strconv.FormatUint(number, 10))}}
	if err := result.readLink(u.RawQuery, u.EscapedFragment(), token); err != nil {
		return pairing{}, err
	}
	return result, nil
}

func (p *pairing) readLink(rawQuery, fragment, token string) error {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return errors.New("Не удалось прочитать ссылку на книгу")
	}
	for key, values := range query {
		if len(values) != 1 || key != "book" && key != "page" {
			return errors.New("В ссылке LibreShelf есть неизвестный или повторяющийся параметр")
		}
	}
	if query.Has("book") {
		id := query.Get("book")
		if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
			return errors.New("Неверный идентификатор книги")
		}
		p.book = strings.ToLower(id)
	}
	if query.Has("page") {
		page, err := strconv.Atoi(query.Get("page"))
		if err != nil || page < 1 || p.book == "" {
			return errors.New("Ссылка на страницу требует номера и идентификатора книги")
		}
		p.page = page
	}
	p.token = strings.TrimSpace(token)
	if fragment != "" {
		values, err := url.ParseQuery(fragment)
		if err != nil || len(values) == 0 {
			return errors.New("QR-код не содержит корректных данных подключения LibreShelf")
		}
		for name, items := range values {
			if len(items) != 1 || items[0] == "" || name != "access" && name != "pin" && name != "invite" {
				return errors.New("QR-код содержит неизвестные или повторяющиеся данные")
			}
		}
		if access := values.Get("access"); access != "" {
			if p.token != "" && p.token != access {
				return errors.New("Токен QR-кода отличается от введённого токена")
			}
			p.token = access
		}
		p.pin, p.invite = strings.ToLower(values.Get("pin")), values.Get("invite")
		if p.pin != "" && (p.origin.Scheme != "https" || !validFingerprint(p.pin)) ||
			p.invite != "" && (p.pin == "" || p.token != "" || len(p.invite) > 128) {
			return errors.New("Проверьте защищённое приглашение из настроек LibreShelf")
		}
	}

	if p.token != "" && !validToken(p.token) {
		return errors.New("Проверьте токен доступа из настроек сервера LibreShelf")
	}
	return nil
}

func validFingerprint(pin string) bool {
	_, err := hex.DecodeString(pin)
	return len(pin) == 64 && err == nil
}

func validToken(token string) bool {
	if len(token) < 24 || len(token) > 128 {
		return false
	}
	for _, r := range token {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func (p pairing) webPath() string {
	if p.book == "" {
		return "/"
	}
	query := url.Values{"book": {p.book}}
	if p.page > 0 {
		query.Set("page", strconv.Itoa(p.page))
	}
	return "/?" + query.Encode()
}
