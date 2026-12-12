package web

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

func TestAndroidDeviceInviteURLRoundTrip(t *testing.T) {
	const httpAddress = "http://192.168.1.20:7420"
	const secureAddress = "https://192.168.1.20:7411"
	pin := strings.Repeat("01", 32)
	invite := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	link := AndroidDeviceInviteURL(httpAddress, secureAddress, pin, invite)
	parsed, err := url.Parse(link)
	if err != nil || !strings.HasPrefix(link, httpAddress+AndroidDeviceInvitationPath+"#") || parsed.RequestURI() != AndroidDeviceInvitationPath {
		t.Fatal("приглашение должно открывать общедоступную страницу, сохраняя данные во фрагменте")
	}
	if got := AndroidDeviceInviteLink(link); got != AndroidDeviceLink(secureAddress, pin, invite) {
		t.Fatal("ссылка для камеры не переходит в приглашение для Android")
	}
	defaultPort := AndroidDeviceInviteURL("http://192.168.1.20:80", secureAddress, pin, invite)
	if !strings.HasPrefix(defaultPort, "http://192.168.1.20"+AndroidDeviceInvitationPath+"#") || AndroidDeviceInviteLink(defaultPort) == "" {
		t.Fatal("браузерный вид ссылки с портом HTTP по умолчанию должен приниматься без изменений")
	}
	for _, rejected := range []string{
		strings.Replace(link, "192.168.1.20", "192.168.1.21", 1),
		strings.Replace(link, "192.168.1.20", "example.test", 1),
		strings.Replace(link, "#", "?", 1),
		strings.Replace(link, AndroidDeviceInvitationPath, "/downloads/libreshelf.apk", 1),
		link + "&invite=" + invite,
		link + "&next=https%3A%2F%2Fexample.test",
		AndroidDeviceLink(secureAddress, pin, invite),
	} {
		if AndroidDeviceInviteLink(rejected) != "" {
			t.Fatal("принята ссылка с подменённым адресом или параметрами")
		}
	}
	if AndroidDeviceInviteURL(httpAddress, secureAddress, pin, invite+"=") != "" || AndroidDeviceInviteURL(httpAddress, secureAddress, strings.Repeat("g", 64), invite) != "" {
		t.Fatal("принято приглашение с некорректным одноразовым кодом или ключом")
	}
}
