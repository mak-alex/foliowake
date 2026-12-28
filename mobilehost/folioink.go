package mobilehost

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"libreshelf/httpapi"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const folioInkRootName = ".folioink-root.pem"

// Доверие FolioInk привязано к точным байтам корневого сертификата. Сохраняем
// его вместе с ключом в одном закрытом файле и не заменяем при ошибке чтения.
func folioInkRoot(dir string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	path := filepath.Join(dir, folioInkRootName)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err = createFolioInkRoot(dir, path); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, nil, err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 8192 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, nil, errors.New("проверьте права файла ключа FolioInk")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	pair, err := tls.X509KeyPair(raw, raw)
	if err != nil {
		return nil, nil, errors.New("повреждён ключ FolioInk")
	}
	root, err := x509.ParseCertificate(pair.Certificate[0])
	key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
	now := time.Now()
	if err != nil || !ok || key.Curve != elliptic.P256() || !root.IsCA || !root.MaxPathLenZero ||
		root.CheckSignatureFrom(root) != nil || now.Before(root.NotBefore) || !now.Before(root.NotAfter) {
		return nil, nil, errors.New("недействительный корневой сертификат FolioInk")
	}
	return root, key, nil
}

func createFolioInkRoot(dir, path string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	template := &x509.Certificate{
		Subject:   pkix.Name{CommonName: "Foliowake FolioInk root"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(20, 0, 0),
		BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign,
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".folioink-root-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: cert}); err == nil {
		err = pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der})
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

// Ключ сервера остаётся в памяти. Android и браузер используют прежние сертификаты.
func folioInkCertificate(dir string, port uint16) (*tls.Certificate, *httpapi.FolioInkDiscovery, error) {
	root, signer, err := folioInkRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		Subject:   pkix.Name{CommonName: httpapi.FolioInkServerName},
		DNSNames:  []string{httpapi.FolioInkServerName},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(2, 0, 0),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if template.NotBefore.Before(root.NotBefore) {
		template.NotBefore = root.NotBefore
	}
	if template.NotAfter.After(root.NotAfter) {
		template.NotAfter = root.NotAfter
	}
	der, err := x509.CreateCertificate(rand.Reader, template, root, &key.PublicKey, signer)
	if err != nil {
		return nil, nil, err
	}
	digest := sha256.Sum256(root.Raw)
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, &httpapi.FolioInkDiscovery{
		Port: port, CA: base64.StdEncoding.EncodeToString(root.Raw), SHA256: hex.EncodeToString(digest[:]),
	}, nil
}
