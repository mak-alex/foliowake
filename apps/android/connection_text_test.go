package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestNativeConnectionStatusUsesSystemLanguage(t *testing.T) {
	_, err := parsePairing("https://8.8.8.8", "")
	if err == nil {
		t.Fatal("публичный адрес принят как локальный")
	}
	for _, test := range []struct {
		preferred []string
		submit    string
		address   string
		totp      string
	}{
		{[]string{"en-US"}, "Connect device", "private IPv4", "authenticator app"},
		{[]string{"ru-RU"}, "Подключить устройство", "частный IPv4", "приложения-аутентификатора"},
		{[]string{"fr-FR", "kk-KZ"}, "Құрылғыны қосу", "жеке IPv4", "Аутентификатор"},
	} {
		language := androidScreenLanguage(test.preferred)
		app := &mobileApp{setup: new(mygo.Window), mode: "device", setupLanguage: language, address: "https://8.8.8.8"}
		screen := ui.NewTester(app.setupView, 320, 380)
		if err := screen.Click(test.submit); err != nil {
			t.Fatal(err)
		}
		message := language.connectionStatus(err.Error())
		status, visible := screen.AccessByRole(ui.RoleStatus, message)
		if !visible || status.Bounds.H <= 0 || !strings.Contains(message, test.address) || app.connecting {
			t.Fatalf("не видно ошибки локального адреса для %v: %q, %+v", test.preferred, message, status)
		}
		if submit, ok := screen.Find(test.submit); !ok || submit.Y+submit.H > 380 {
			t.Fatalf("кнопка недоступна при ширине 320 dp для %v: %+v", test.preferred, submit)
		}
		if code := language.connectionStatus(errTOTPRequired.Error()); !strings.Contains(code, test.totp) {
			t.Fatalf("неверное сообщение о коде для %v: %q", test.preferred, code)
		}
	}
	english := androidScreenLanguage([]string{"en-US"})
	if got := english.connectionStatus("Вход выполнен. Проверяем доступ к библиотеке…"); got != "You signed in. Checking library access…" {
		t.Fatalf("потеряно промежуточное состояние: %q", got)
	}
	if got := english.connectionStatus("Вход выполнен. " + errServerKeyChanged.Error()); !strings.HasPrefix(got, "You signed in. The server key differs") {
		t.Fatalf("потеряна причина сбоя после входа: %q", got)
	}
	if got := english.connectionStatus("Произвольная ошибка сервера"); got == "" || strings.Contains(got, "ошибка") {
		t.Fatalf("общее сообщение не переведено: %q", got)
	}
}

func TestNativeConnectionModesFitNarrowScreen(t *testing.T) {
	for _, test := range []struct {
		language      androidLanguage
		device, token string
	}{
		{"ru", "Как устройство", "По токену"},
		{"en", "As a device", "Use token"},
		{"kk", "Құрылғы ретінде", "Токен арқылы"},
	} {
		app := &mobileApp{mode: "account", setupLanguage: test.language}
		screen := ui.NewTester(app.setupView, 240, 600)
		for _, label := range []string{test.device, test.token} {
			bounds, ok := screen.Find(label)
			if !ok || bounds.X+bounds.W > 224 {
				t.Errorf("%s: кнопка %q выходит за отступ формы: %+v", test.language, label, bounds)
			}
		}
	}
}

func TestNativeConnectionLinkErrorsKeepTheirMeaning(t *testing.T) {
	_, err := parsePairing("https://192.168.1.12:7411?page=2", "")
	if err == nil {
		t.Fatal("ссылка без идентификатора книги принята")
	}
	for _, test := range []struct {
		language androidLanguage
		want     string
	}{
		{"ru", "номера и идентификатора книги"},
		{"en", "a page number and a book ID"},
		{"kk", "бет нөмірі мен кітап идентификаторы"},
	} {
		if got := test.language.connectionStatus(err.Error()); !strings.Contains(got, test.want) {
			t.Errorf("%s: %q", test.language, got)
		}
	}
	for key, translated := range connectionStatusByMessage {
		for index, message := range translated {
			if strings.TrimSpace(message) == "" {
				t.Errorf("%q: отсутствует перевод %d", key, index+1)
			}
		}
	}
}
