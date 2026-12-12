package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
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
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

type MobileServerStatus struct {
	SecureURL   string   `json:"secure_url,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	SecureQR    string   `json:"secure_qr,omitempty"`
	SecureError string   `json:"secure_error,omitempty"`
	Running     bool     `json:"running"`
	Addresses   []string `json:"addresses"`
	URL         string   `json:"url,omitempty"`
	Token       string   `json:"token,omitempty"`
	QR          string   `json:"qr,omitempty"`
	Error       string   `json:"error,omitempty"`
}

type mobileListener struct {
	secureListener                                net.Listener
	secureURL, secureQR, fingerprint, secureError string
	listener                                      net.Listener
	discovery                                     *net.UDPConn
	server                                        *http.Server
	cancel                                        context.CancelFunc
	url                                           string
	token                                         string
	qr                                            string
}

// MobileServer управляет отдельным сеансом доступа из локальной сети.
type MobileServer struct {
	app       *service.App
	ctx       context.Context
	apk       string
	mu        sync.Mutex
	active    *mobileListener
	lastError string
}

func newMobileServer(ctx context.Context, app *service.App) *MobileServer {
	return &MobileServer{ctx: ctx, app: app}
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
func (m *MobileServer) Status() MobileServerStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked(mobileAddresses())
}

func (m *MobileServer) statusLocked(addresses []string) MobileServerStatus {
	value := MobileServerStatus{Addresses: addresses, Error: m.lastError}
	if a := m.active; a != nil {
		a.updateURL(addresses)
		value.Running, value.URL, value.Token, value.QR = true, a.url, a.token, a.qr
		value.SecureURL, value.Fingerprint, value.SecureQR, value.SecureError = a.secureURL, a.fingerprint, a.secureQR, a.secureError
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

func (m *MobileServer) tokenPath() string {
	return filepath.Join(m.app.DataDir, ".mobile-access")
}

func (m *MobileServer) token() (string, error) {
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
func (m *MobileServer) Start(address string, port int) (MobileServerStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	addresses := mobileAddresses()
	if m.active != nil {
		return m.statusLocked(addresses), nil
	}
	if address != "0.0.0.0" && !slices.Contains(addresses, address) {
		return MobileServerStatus{}, errors.New("выберите доступный адрес локальной сети")
	}
	if port < 0 || port > 65535 {
		return MobileServerStatus{}, errors.New("порт должен быть в диапазоне 0–65535")
	}
	var config net.ListenConfig
	listener, err := config.Listen(m.ctx, "tcp4", net.JoinHostPort(address, strconv.Itoa(port)))
	if err != nil {
		return MobileServerStatus{}, fmt.Errorf("не удалось запустить мобильный сервер: %w", err)
	}
	token, err := m.token()
	if err != nil {
		_ = listener.Close()
		return MobileServerStatus{}, fmt.Errorf("ключ мобильного доступа: %w", err)
	}
	ctx, cancel := context.WithCancel(m.ctx)
	active := &mobileListener{listener: listener, cancel: cancel, token: token}
	active.server = &http.Server{
		Handler: httpapi.WithAndroidAPK(httpapi.NewMobile(m.app, token), m.apk), BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20,
	}
	m.active, m.lastError = active, ""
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
		active.server.Handler = httpapi.WithMobileOwnerProof(active.server.Handler, token, pin)
		wrapped := tls.NewListener(active.secureListener, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
		go func() { _ = active.server.Serve(wrapped) }()
	} else {
		active.secureError = fmt.Sprintf("Защищённый вход недоступен: %v", err)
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

func (m *MobileServer) serve(active *mobileListener) {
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
func (m *MobileServer) Stop() MobileServerStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeLocked()
	if err := os.Remove(m.tokenPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		m.lastError = "Не удалось отозвать сохранённый токен: " + err.Error()
	}
	return m.statusLocked(mobileAddresses())
}

func (m *MobileServer) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeLocked()
}

func (m *MobileServer) closeLocked() {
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

// BookURL формирует ссылку на текущий слушатель без данных аутентификации.
func (m *MobileServer) BookURL(bookID string) (string, error) {
	query, err := readerLaunchQuery(bookID, 0)
	if err != nil {
		return "", err
	}
	if len(query) == 0 {
		return "", errors.New("выберите книгу для ссылки")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		return "", errors.New("сначала запустите мобильный сервер в настройках")
	}
	m.active.updateURL(mobileAddresses())
	return m.active.url + "/?" + query.Encode(), nil
}
