package web

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const AndroidPackagePath = "/downloads/libreshelf.apk"
const AndroidUpdatePath = "/downloads/libreshelf.json"
const AndroidPackageMaxBytes = 512 << 20
const AndroidDeviceInviteMinCode = 204
const AndroidDeviceInvitationPath = "/connect/device"

// AndroidDeviceLink кодирует приглашение, которое открывает само приложение.
func AndroidDeviceLink(server, pin, invite string) string {
	target := url.URL{Scheme: "libreshelf", Host: "device", RawQuery: url.Values{
		"server": {server}, "pin": {pin}, "invite": {invite},
	}.Encode()}
	return target.String()
}

// AndroidDeviceInviteURL создаёт ссылку для камеры, сохраняя приглашение во фрагменте.
func AndroidDeviceInviteURL(httpOrigin, server, pin, invite string) string {
	home, httpIP := deviceInviteOrigin(httpOrigin, "http")
	secure, secureIP := deviceInviteOrigin(server, "https")
	if home == "" || secure == "" || httpIP != secureIP || len(pin) != 64 || len(invite) != 43 {
		return ""
	}
	if _, err := hex.DecodeString(pin); err != nil {
		return ""
	}
	if decoded, err := base64.RawURLEncoding.Strict().DecodeString(invite); err != nil || len(decoded) != 32 {
		return ""
	}
	fragment := url.Values{"server": {secure}, "pin": {pin}, "invite": {invite}}
	return home + AndroidDeviceInvitationPath + "#" + fragment.Encode()
}

// AndroidDeviceInviteLink восстанавливает ссылку для приложения из проверенного адреса QR.
func AndroidDeviceInviteLink(raw string) string {
	if len(raw) > 512 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Path != AndroidDeviceInvitationPath || u.Fragment == "" {
		return ""
	}
	fields, err := url.ParseQuery(u.EscapedFragment())
	if err != nil {
		return ""
	}
	home := u.Scheme + "://" + u.Host
	server, pin, invite := fields.Get("server"), fields.Get("pin"), fields.Get("invite")
	if AndroidDeviceInviteURL(home, server, pin, invite) != raw {
		return ""
	}
	return AndroidDeviceLink(server, pin, invite)
}

func deviceInviteOrigin(raw, scheme string) (string, netip.Addr) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != scheme || u.Opaque != "" || u.User != nil || u.Path != "" && u.Path != "/" ||
		u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || strings.HasSuffix(u.Host, ":") {
		return "", netip.Addr{}
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return "", netip.Addr{}
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if scheme == "https" {
			port = "443"
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return "", netip.Addr{}
	}
	if scheme == "http" && number == 80 {
		return "http://" + ip.String(), ip
	}
	return scheme + "://" + net.JoinHostPort(ip.String(), strconv.FormatUint(number, 10)), ip
}

// AndroidPackage описывает одну неизменяемую сборку установщика.
type AndroidPackage struct {
	Version string   `json:"version"`
	Code    int64    `json:"version_code"`
	Size    int64    `json:"size"`
	SHA256  string   `json:"sha256"`
	Changes []string `json:"changes,omitempty"`
}

func (p AndroidPackage) Valid() bool {
	_, err := hex.DecodeString(p.SHA256)
	if err != nil || len(p.SHA256) != 64 || p.Code <= 0 || p.Size <= 0 || p.Size > AndroidPackageMaxBytes || len(p.Version) == 0 || len(p.Version) > 64 || len(p.Changes) > 8 {
		return false
	}
	for _, change := range p.Changes {
		if len(change) == 0 || len(change) > 384 {
			return false
		}
	}
	return true
}

// ReadAndroidPackage проверяет манифест опубликованного APK.
func ReadAndroidPackage(fileName string, size int64) (AndroidPackage, error) {
	var build AndroidPackage
	manifest, err := os.Open(fileName + ".json")
	if err != nil {
		return build, err
	}
	defer manifest.Close()
	if json.NewDecoder(io.LimitReader(manifest, 4096)).Decode(&build) != nil || !build.Valid() || build.Size != size {
		return AndroidPackage{}, errors.New("неверный манифест APK")
	}
	return build, nil
}
