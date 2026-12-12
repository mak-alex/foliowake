package main

import (
	"net/netip"
	"net/url"
	"testing"

	"libreshelf/landiscovery"
)

func TestLANPrefillRespectsManualAddressAndAuthenticationMode(t *testing.T) {
	server := landiscovery.Server{HTTP: netip.MustParseAddrPort("192.168.20.46:7410"), SecurePort: 7520}
	app := &mobileApp{mode: "account", credentials: accountForm{Login: "family", Password: "example-password"}, lan: lanSearch{servers: []landiscovery.Server{server}}}
	app.prefillLAN()
	if app.address != "https://192.168.20.46:7520" || app.token != "" || app.last.origin != nil ||
		app.credentials.Login != "family" || app.credentials.Password != "example-password" {
		t.Fatal("обнаружение должно заполнить только защищённый адрес")
	}
	app.changeLANMode("token")
	if app.address != "http://192.168.20.46:7410" || app.token != "" {
		t.Fatal("выбор доступа по токену должен использовать объявленный порт HTTP")
	}
	app.address = "192.168.31.12:8080"
	app.prefillLAN()
	if app.address != "192.168.31.12:8080" {
		t.Fatal("поиск не должен заменять введённый вручную адрес")
	}
}

func TestAccountLANOriginUsesDiscoveredSecurePortAndDefaultFallback(t *testing.T) {
	app := &mobileApp{lan: lanSearch{servers: []landiscovery.Server{{HTTP: netip.MustParseAddrPort("192.168.20.46:7410"), SecurePort: 7520}}}}
	for _, test := range []struct{ address, want string }{
		{"http://192.168.20.46:7410", "https://192.168.20.46:7520"},
		{"https://192.168.20.46:7410", "https://192.168.20.46:7520"},
		{"http://192.168.31.47:7410", "https://192.168.31.47:7411"},
		{"https://192.168.31.47:7410", "https://192.168.31.47:7411"},
		{"https://192.168.31.47:7520", "https://192.168.31.47:7520"},
		{"http://192.168.31.47:8080", "http://192.168.31.47:8080"},
	} {
		origin, _ := url.Parse(test.address)
		if got := app.accountLANOrigin(origin).String(); got != test.want {
			t.Errorf("Адрес %s преобразован в %s, ожидался %s", test.address, got, test.want)
		}
	}
}
