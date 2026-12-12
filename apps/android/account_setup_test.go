package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"libreshelf/web"
)

func TestDeviceSetupUsesOnlyTheAddress(t *testing.T) {
	app := &mobileApp{mode: "device", address: "192.168.1.3:7410"}
	screen := ui.NewTester(app.setupView, 320, 380)
	for _, label := range []string{"Никнейм или почта", "Пароль", "Токен доступа"} {
		if _, ok := screen.AccessByRole(ui.RoleText, label); ok {
			t.Errorf("В обычной форме подключения появилось поле %q", label)
		}
	}
	if _, ok := screen.Find("Подключить устройство"); !ok {
		t.Fatal("Нет кнопки подключения устройства")
	}
	app = &mobileApp{mode: "account", address: web.AndroidDeviceInviteURL(
		"http://192.168.1.3:7410", "https://192.168.1.3:7411", strings.Repeat("b", 64), strings.Repeat("A", 43))}
	screen = ui.NewTester(app.setupView, 320, 380)
	if _, ok := screen.Find("Подключить устройство"); !ok {
		t.Fatal("Вставленное приглашение оставило форму обычного входа")
	}
}

func TestAccountSetupShowsVisibleFieldsAndStatus(t *testing.T) {
	app := &mobileApp{mode: "account", needsCode: true, address: "https://192.168.20.46:7411",
		message: "Введите код из приложения-аутентификатора"}
	screen := ui.NewTester(app.setupView, 360, 480)
	for _, label := range []string{"Никнейм или почта", "Пароль", "Одноразовый код"} {
		if _, ok := screen.AccessByRole(ui.RoleText, label); !ok {
			t.Errorf("Форма не показывает %q: %q", label, screen.Texts())
		}
	}
	status, ok := screen.AccessByRole(ui.RoleStatus, app.message)
	if !ok || status.Bounds.H <= 0 {
		t.Errorf("Сообщение о входе не видно: %+v", status)
	}
	submit, ok := screen.Find("Войти")
	if !ok || submit.Y < 0 || submit.Y+submit.H > 480 {
		t.Errorf("Кнопка входа недоступна без прокрутки: %+v", submit)
	}
}

func TestAccountSubmitWithEmptyFieldsShowsFeedback(t *testing.T) {
	app := &mobileApp{setup: new(mygo.Window), mode: "account", address: "https://192.168.20.46:7411"}
	screen := ui.NewTester(app.setupView, 320, 380)
	for _, label := range screen.Texts() {
		if strings.Contains(strings.ToLower(label), "отпечаток") {
			t.Fatalf("Форма требует ручной проверки сертификата: %q", label)
		}
	}
	if err := screen.Click("Войти"); err != nil {
		t.Fatal(err)
	}
	status, ok := screen.AccessByRole(ui.RoleStatus, "Введите никнейм или почту")
	if !ok || status.Bounds.H <= 0 || app.connecting {
		t.Fatalf("Нажатие с незаполненной формой не показало ошибку: %+v", status)
	}
}

func TestAccountFirstContactUsesOnlyTLSAndKeepsPinForSecondFactor(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/api/v1/auth/login" || r.Method != http.MethodPost || r.TLS == nil {
			t.Errorf("Неожиданный запрос при входе: %s", r.URL.Path)
		}
		var form accountForm
		if err := json.NewDecoder(r.Body).Decode(&form); err != nil || form.Login != "family@example.org" || form.Password != "fixture-password" {
			t.Errorf("Неверный формат входа: %v", err)
		}
		switch form.Code {
		case "":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"code":"totp_required"}`)
		case "123456":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"code":"invalid_credentials"}`)
		default:
			_, _ = fmt.Fprint(w, `{"token":"localFixtureTokenMoreThanTwentyFour","profile":{"id":"family-profile"}}`)
		}
	}))
	defer server.Close()
	origin, _ := url.Parse(server.URL)
	pair := pairing{origin: origin}
	form := accountForm{Login: " family@example.org ", Password: "fixture-password"}
	if _, err := authenticate(t.Context(), server.Client(), pair, form); !errors.Is(err, errAccountPin) {
		t.Fatalf("Вход без проверенного ключа принят: %v", err)
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo))
	trusted, err := trustAccountServer(t.Context(), lanClient(), pair)
	if err != nil || trusted.pin != pin || requests.Load() != 0 {
		t.Fatalf("Проверка сертификата отправила HTTP-запрос или потеряла отпечаток: %v", err)
	}
	if _, err := authenticate(t.Context(), lanClient(), trusted, form); !errors.Is(err, errTOTPRequired) {
		t.Fatalf("Сервер не запросил второй фактор: %v", err)
	}
	form.Code = "123456"
	if _, err := authenticate(t.Context(), lanClient(), trusted, form); err == nil || !strings.Contains(err.Error(), "одноразовый код") {
		t.Fatalf("Ошибка второго фактора непонятна: %v", err)
	}
	form.Code = "654321"
	account, err := authenticate(t.Context(), lanClient(), trusted, form)
	if err != nil || account.accountID != "family-profile" || account.pin != pin || requests.Load() != 3 {
		t.Fatalf("Вход с проверенным ключом и кодом не завершился: %v", err)
	}
}

func TestAccountLinkCannotReplaceSavedServerKey(t *testing.T) {
	origin, _ := url.Parse("https://192.168.20.46:7411")
	saved := pairing{origin: origin, pin: strings.Repeat("a", 64)}
	app := &mobileApp{setup: new(mygo.Window), mode: "account", last: saved, address: origin.String() + "#pin=" + strings.Repeat("b", 64)}
	app.connect()
	if app.message != errServerKeyChanged.Error() || app.connecting {
		t.Fatalf("Ссылка с другим ключом не была отклонена: %s", app.message)
	}
	pair := pairing{origin: origin}
	if err := pair.useSavedPin(saved); err != nil || pair.pin != saved.pin {
		t.Fatalf("При ручном вводе адреса не использован сохранённый ключ: %v", err)
	}
}
