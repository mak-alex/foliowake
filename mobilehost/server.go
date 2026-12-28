// Package mobilehost запускает транспорт домашней библиотеки для локальной сети.
package mobilehost

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"libreshelf/httpapi"
	"libreshelf/landiscovery"
	"libreshelf/service"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

type Status struct {
	FolioInkSHA256    string   `json:"folioink_sha256,omitempty"`
	BrowserURL        string   `json:"browser_url,omitempty"`
	CertificateSHA256 string   `json:"certificate_sha256,omitempty"`
	SecureURL         string   `json:"secure_url,omitempty"`
	Fingerprint       string   `json:"fingerprint,omitempty"`
	SecureQR          string   `json:"secure_qr,omitempty"`
	SecureError       string   `json:"secure_error,omitempty"`
	Running           bool     `json:"running"`
	Addresses         []string `json:"addresses"`
	URL               string   `json:"url,omitempty"`
	Token             string   `json:"token,omitempty"`
	QR                string   `json:"qr,omitempty"`
	Error             string   `json:"error,omitempty"`
}

type mobileListener struct {
	folioInkSHA256                                string
	certificateSHA256                             string
	done                                          chan struct{}
	secureListener                                net.Listener
	secureURL, secureQR, fingerprint, secureError string
	browserURL                                    string
	listener                                      net.Listener
	discovery                                     *net.UDPConn
	server                                        *http.Server
	cancel                                        context.CancelFunc
	url                                           string
	token                                         string
	qr                                            string
}

// Server управляет отдельным сеансом доступа из локальной сети.
type Server struct {
	app       *service.App
	ctx       context.Context
	apk       string
	browser   *BrowserCertificate
	mu        sync.Mutex
	active    *mobileListener
	done      <-chan struct{}
	lastError string
}

// New создаёт слушатель для открытой библиотеки.
func New(ctx context.Context, app *service.App, apk string, browser *BrowserCertificate) *Server {
	return &Server{ctx: ctx, app: app, apk: apk, browser: browser}
}

func mobileAddresses() []string {
	addresses := []string{}
	interfaces, _ := net.Interfaces()
	for _, item := range interfaces {
		if item.Flags&net.FlagUp == 0 || item.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		values, _ := item.Addrs()
		for _, value := range values {
			ip, _, err := net.ParseCIDR(value.String())
			if err == nil && ip.To4() != nil && ip.IsPrivate() {
				addresses = append(addresses, ip.String())
			}
		}
	}
	return orderedMobileAddresses(addresses, defaultMobileIPv4())
}

func defaultMobileIPv4() string {
	// UDP-сокет узнаёт выбранный системой маршрут, не отправляя пакет.
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 9})
	if err != nil {
		return ""
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

func orderedMobileAddresses(addresses []string, preferred string) []string {
	slices.Sort(addresses)
	addresses = slices.Compact(addresses)
	if i := slices.Index(addresses, preferred); i > 0 {
		copy(addresses[1:i+1], addresses[:i])
		addresses[0] = preferred
	}
	return addresses
}

// Status возвращает сведения о подключении только доверенной странице окна.
func (m *Server) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked(mobileAddresses())
}

// ListenAddress возвращает фактический адрес слушателя для перезапуска приложения.
func (m *Server) ListenAddress() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		return ""
	}
	return m.active.listener.Addr().String()
}

func (m *Server) statusLocked(addresses []string) Status {
	value := Status{Addresses: addresses, Error: m.lastError}
	if a := m.active; a != nil {
		a.updateURL(addresses)
		value.Running, value.URL, value.Token, value.QR = true, a.url, a.token, a.qr
		value.SecureURL, value.Fingerprint, value.SecureQR, value.SecureError = a.secureURL, a.fingerprint, a.secureQR, a.secureError
		value.CertificateSHA256, value.BrowserURL = a.certificateSHA256, a.browserURL
		value.FolioInkSHA256 = a.folioInkSHA256
	}
	return value
}

func (a *mobileListener) updateURL(addresses []string) {
	bound := a.listener.Addr().(*net.TCPAddr)
	host := bound.IP.String()
	if bound.IP.IsUnspecified() {
		host = "127.0.0.1"
		if len(addresses) > 0 {
			host = addresses[0]
		}
	}
	address := "http://" + net.JoinHostPort(host, strconv.Itoa(bound.Port))
	if address != a.url {
		// Токен передаётся клиенту во фрагменте ссылки и не попадает в HTTP-запрос.
		qr, err := qrcode.Encode(address+"/#access="+a.token, qrcode.Medium, 256)
		if err == nil {
			a.url, a.qr = address, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(qr)
		}
	}
	if a.secureListener != nil {
		secureBound := a.secureListener.Addr().(*net.TCPAddr)
		secure := "https://" + net.JoinHostPort(host, strconv.Itoa(secureBound.Port))
		if secure != a.secureURL {
			link := secure + "/#" + url.Values{"pin": {a.fingerprint}}.Encode()
			if qr, err := qrcode.Encode(link, qrcode.Medium, 256); err == nil {
				a.secureURL, a.secureQR = secure, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(qr)
			}
		}
	}
}

func (m *Server) tokenPath() string {
	return filepath.Join(m.app.DataDir, ".mobile-access")
}

func (m *Server) token() (string, error) {
	data, err := os.ReadFile(m.tokenPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if len(data) == 43 {
		if decoded, err := base64.RawURLEncoding.Strict().DecodeString(string(data)); err == nil && len(decoded) == 32 {
			return string(data), nil
		}
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	value := base64.RawURLEncoding.EncodeToString(secret[:])
	file, err := os.CreateTemp(m.app.DataDir, ".mobile-access-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	if _, err = file.WriteString(value); err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	return value, os.Rename(file.Name(), m.tokenPath())
}

// Start открывает локальный адрес с сохранённым токеном подключённых устройств.
func (m *Server) Start(address string, port int) (Status, error) {
	return m.StartWithLANReader(address, port, false)
}

// StartWithLANReader дополнительно включает гостевое чтение на HTTP-слушателе.
func (m *Server) StartWithLANReader(address string, port int, lanWeb bool) (Status, error) {
	return m.StartWithLANAdmin(address, port, lanWeb, nil)
}

// StartWithLANAdmin разрешает отдельный ограниченный вход только на HTTP-порту DSM.
func (m *Server) StartWithLANAdmin(address string, port int, lanWeb bool, password *httpapi.LANAdminPassword) (_ Status, err error) {
	if password != nil && (!lanWeb || port != 17410) {
		return Status{}, errors.New("для локального администратора требуются --lan-web и частный IPv4 на порту 17410")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	defer func() {
		if err != nil {
			m.lastError = err.Error()
		}
	}()
	addresses := mobileAddresses()
	if m.active != nil {
		return m.statusLocked(addresses), nil
	}
	if address != "0.0.0.0" && !slices.Contains(addresses, address) {
		return Status{}, errors.New("выберите доступный адрес локальной сети")
	}
	if port < 0 || port > 65535 {
		return Status{}, errors.New("порт должен быть в диапазоне 0–65535")
	}
	var subnet netip.Prefix
	if lanWeb {
		subnet, err = connectedLANPrefix(address)
		if err != nil {
			return Status{}, err
		}
	}
	var config net.ListenConfig
	listener, err := config.Listen(m.ctx, "tcp4", net.JoinHostPort(address, strconv.Itoa(port)))
	if err != nil {
		return Status{}, fmt.Errorf("не удалось запустить мобильный сервер: %w", err)
	}
	token, err := m.token()
	if err != nil {
		_ = listener.Close()
		return Status{}, fmt.Errorf("ключ мобильного доступа: %w", err)
	}
	ctx, cancel := context.WithCancel(m.ctx)
	active := &mobileListener{listener: listener, cancel: cancel, token: token, done: make(chan struct{})}
	active.server = &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20,
	}
	protected := httpapi.WithAndroidAPK(httpapi.NewMobile(m.app, token), m.apk)
	var folioInk *httpapi.FolioInkDiscovery
	var secureTLS *tls.Config
	if lanWeb {
		bound := listener.Addr().(*net.TCPAddr).AddrPort()
		active.browserURL = "http://" + bound.String()
	}
	m.active, m.done, m.lastError = active, active.done, ""
	// Защищённый вход под учётной записью не меняет адрес для прежних устройств.
	securePort := 0
	if port > 0 && port < 65535 {
		securePort = port + 1
	}
	certificate, pin, err := mobileCertificate(m.app.DataDir, addresses)
	if err == nil {
		active.secureListener, err = config.Listen(ctx, "tcp4", net.JoinHostPort(address, strconv.Itoa(securePort)))
	}
	if err == nil {
		active.fingerprint = pin
		certificateDigest := sha256.Sum256(certificate.Certificate[0])
		active.certificateSHA256 = hex.EncodeToString(certificateDigest[:])
		protected = httpapi.WithMobileOwnerProof(protected, token, pin)
		secureTLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}}
		var folioInkTLS *tls.Certificate
		if lanWeb && (m.browser == nil || !strings.EqualFold(m.browser.host, httpapi.FolioInkServerName)) {
			secure := active.secureListener.Addr().(*net.TCPAddr).AddrPort()
			var certErr error
			folioInkTLS, folioInk, certErr = folioInkCertificate(m.app.DataDir, secure.Port())
			if certErr != nil {
				log.Printf("Подключение FolioInk недоступно: %v", certErr)
			} else {
				active.folioInkSHA256 = folioInk.SHA256
				protected = httpapi.WithFolioInkPairing(protected, secure, subnet)
			}
		}
		if m.browser != nil {
			active.browserURL = "https://" + net.JoinHostPort(m.browser.host, strconv.Itoa(active.secureListener.Addr().(*net.TCPAddr).Port))
		}
		secureTLS.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if m.browser != nil && strings.EqualFold(hello.ServerName, m.browser.host) {
				return &m.browser.value, nil
			}
			if folioInkTLS != nil && strings.EqualFold(hello.ServerName, httpapi.FolioInkServerName) {
				return folioInkTLS, nil
			}
			// Android закрепляет ключ одноэлементного сертификата с IP-адресом.
			return &certificate, nil
		}
	} else {
		active.secureError = fmt.Sprintf("Защищённый вход недоступен: %v", err)
	}
	active.server.Handler = protected
	if lanWeb {
		guest := httpapi.NewLANReaderWithAdmin(m.app, listener.Addr().(*net.TCPAddr).AddrPort(), subnet, m.apk, folioInk, password)
		active.server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil {
				guest.ServeHTTP(w, r)
				return
			}
			protected.ServeHTTP(w, r)
		})
	}
	if secureTLS != nil {
		wrapped := tls.NewListener(active.secureListener, secureTLS)
		go func() { _ = active.server.Serve(wrapped) }()
	}
	var secureAddr netip.AddrPort
	if active.secureListener != nil {
		secureAddr = active.secureListener.Addr().(*net.TCPAddr).AddrPort()
	}
	active.discovery, err = landiscovery.Advertise(ctx, listener.Addr().(*net.TCPAddr).AddrPort(), secureAddr)
	if err != nil {
		log.Printf("Обнаружение LibreShelf в локальной сети недоступно: %v", err)
	}
	go m.serve(active)
	return m.statusLocked(addresses), nil
}

func (m *Server) serve(active *mobileListener) {
	defer close(active.done)
	err := active.server.Serve(active.listener)
	if active.discovery != nil {
		_ = active.discovery.Close()
	}
	if active.secureListener != nil {
		_ = active.secureListener.Close()
	}
	active.cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == active {
		m.active = nil
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.lastError = fmt.Sprintf("мобильный сервер остановлен: %v", err)
		}
	}
}

// Stop останавливает только сетевой слушатель окна и аннулирует его токен.
func (m *Server) Stop() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeLocked()
	if err := os.Remove(m.tokenPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		m.lastError = "Не удалось отозвать сохранённый токен: " + err.Error()
	}
	return m.statusLocked(mobileAddresses())
}

// Done закрывается, когда завершается текущий слушатель.
func (m *Server) Done() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.done
}

// Close завершает работу слушателя с сохранением ключей подключения.
func (m *Server) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeLocked()
}

func (m *Server) closeLocked() {
	if active := m.active; active != nil {
		m.active = nil
		active.cancel()
		_ = active.listener.Close()
		if active.discovery != nil {
			_ = active.discovery.Close()
		}
		if active.secureListener != nil {
			_ = active.secureListener.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := active.server.Shutdown(ctx); err != nil {
			_ = active.server.Close()
		}
	}
	m.lastError = ""
}

// ErrServerNotRunning означает, что мобильный сервер не запущен.
var ErrServerNotRunning = errors.New("сначала запустите мобильный сервер в настройках")

// BookURL формирует ссылку на текущий слушатель без данных аутентификации.
func (m *Server) BookURL(bookID string) (string, error) {
	query, err := ReaderLaunchQuery(bookID, 0)
	if err != nil {
		return "", err
	}
	if len(query) == 0 {
		return "", errors.New("выберите книгу для ссылки")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		return "", ErrServerNotRunning
	}
	m.active.updateURL(mobileAddresses())
	return m.active.url + "/?" + query.Encode(), nil
}

// ReaderLaunchQuery проверяет адрес книги для открытия из оболочки.
func ReaderLaunchQuery(bookID string, page int) (url.Values, error) {
	if page < 0 || (page > 0 && bookID == "") {
		return nil, errors.New("физическая страница PDF требует --book-id и положительный номер")
	}
	if bookID == "" {
		return nil, nil
	}
	if _, err := hex.DecodeString(bookID); err != nil || len(bookID) != 32 {
		return nil, errors.New("неверный идентификатор книги")
	}
	query := url.Values{"book": {strings.ToLower(bookID)}}
	if page > 0 {
		query.Set("page", strconv.Itoa(page))
	}
	return query, nil
}
