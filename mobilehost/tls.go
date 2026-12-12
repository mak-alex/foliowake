package mobilehost

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
	"libreshelf/web"
)

// BrowserCertificate назначает отдельный сертификат точному DNS-имени браузерного клиента.
type BrowserCertificate struct {
	host  string
	value tls.Certificate
}

// LoadBrowserCertificate проверяет имя и материалы защищённого браузерного подключения.
func LoadBrowserCertificate(host, certificatePath, keyPath string) (*BrowserCertificate, error) {
	if host == "" && certificatePath == "" && keyPath == "" {
		return nil, nil
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" || net.ParseIP(host) != nil || certificatePath == "" || keyPath == "" {
		return nil, errors.New("для браузерного HTTPS укажите вместе DNS-имя, сертификат и ключ")
	}
	certificate, err := tls.LoadX509KeyPair(certificatePath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("загрузка сертификата браузерного HTTPS: %w", err)
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("проверка сертификата браузерного HTTPS: %w", err)
	}
	if err := leaf.VerifyHostname(host); err != nil {
		return nil, fmt.Errorf("имя браузерного HTTPS: %w", err)
	}
	if now := time.Now(); now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return nil, errors.New("сертификат браузерного HTTPS находится вне срока действия")
	}
	return &BrowserCertificate{host: host, value: certificate}, nil
}

func mobileCertificate(dir string, addresses []string) (tls.Certificate, string, error) {
	key, err := mobileKey(filepath.Join(dir, ".mobile-tls-key"))
	if err != nil {
		return tls.Certificate{}, "", err
	}
	pub := key.Public().(ed25519.PublicKey)
	publicDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	pin := sha256.Sum256(publicDER)
	now := time.Now()
	template := &x509.Certificate{
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(5, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, DNSNames: []string{"localhost"},
	}
	for _, value := range addresses {
		if ip := net.ParseIP(value); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, hex.EncodeToString(pin[:]), nil
}

func mobileKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		block, _ := pem.Decode(data)
		if block != nil {
			key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if private, ok := key.(ed25519.PrivateKey); err == nil && ok {
				return private, nil
			}
		}
		return nil, fmt.Errorf("повреждён ключ защищённого подключения")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".mobile-tls-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	if err = pem.Encode(file, &pem.Block{Type: "PRIVATE KEY", Bytes: der}); err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	return key, os.Rename(file.Name(), path)
}

// InviteQR связывает одноразовое приглашение с доверенным ключом домашнего сервера.
func (m *Server) InviteQR(invite string) (map[string]string, error) {
	if len(invite) < 24 || len(invite) > 128 || strings.ContainsFunc(invite, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) {
		return nil, errors.New("некорректное приглашение")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		return nil, errors.New("сначала запустите сервер в настройках")
	}
	m.active.updateURL(mobileAddresses())
	if m.active.secureURL == "" {
		return nil, errors.New("защищённый адрес недоступен")
	}
	link := m.active.secureURL + "/#" + url.Values{"pin": {m.active.fingerprint}, "invite": {invite}}.Encode()
	return mobileLinkQR(link)
}

// DeviceInviteQR формирует ссылку на страницу подключения в локальной сети.
func (m *Server) DeviceInviteQR(invite string) (map[string]string, error) {
	code, err := base64.RawURLEncoding.Strict().DecodeString(invite)
	if len(invite) != 43 || len(code) != 32 || err != nil {
		return nil, errors.New("некорректное приглашение")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		return nil, errors.New("сначала запустите сервер в настройках")
	}
	m.active.updateURL(mobileAddresses())
	link := web.AndroidDeviceInviteURL(m.active.url, m.active.secureURL, m.active.fingerprint, invite)
	if link == "" {
		return nil, errors.New("защищённый адрес в локальной сети недоступен")
	}
	result, err := mobileLinkQR(link)
	if err == nil && m.apk != "" {
		if info, statErr := os.Stat(m.apk); statErr == nil && info.Mode().IsRegular() {
			if build, manifestErr := web.ReadAndroidPackage(m.apk, info.Size()); manifestErr == nil && build.Code >= web.AndroidDeviceInviteMinCode {
				result["apk"] = m.active.url + web.AndroidPackagePath
			}
		}
	}
	return result, err
}

// OwnerQR выдаёт защищённый QR исключительно доверенному окну владельца.
func (m *Server) OwnerQR() (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		return nil, errors.New("сначала запустите сервер в настройках")
	}
	m.active.updateURL(mobileAddresses())
	if m.active.secureURL == "" {
		return nil, errors.New("защищённый адрес недоступен")
	}
	return mobileLinkQR(m.active.secureURL + "/#" + url.Values{"pin": {m.active.fingerprint}, "access": {m.active.token}}.Encode())
}

func mobileLinkQR(link string) (map[string]string, error) {
	code, err := qrcode.Encode(link, qrcode.Medium, 256)
	if err != nil {
		return nil, err
	}
	return map[string]string{"url": link, "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(code)}, nil
}
