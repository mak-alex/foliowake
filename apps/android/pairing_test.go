package main

import (
	"strings"
	"testing"
)

func TestPairingSeparatesCredentialsFromBookNavigation(t *testing.T) {
	token := strings.Repeat("s", 43)
	const bookID = "01020304050607080900010203040506"
	link := "http://192.168.1.12:19560/?book=" + bookID + "&page=16#access=" + token
	pair, err := parsePairing(link, "")
	if err != nil {
		t.Fatal(err)
	}
	if pair.origin.String() != "http://192.168.1.12:19560" || pair.token != token || pair.webPath() != "/?book="+bookID+"&page=16" {
		t.Fatal("адрес, токен и переход к книге должны оставаться раздельными")
	}
	bookOnly, err := parsePairing("http://192.168.1.12:19560/?book="+bookID, "")
	if err != nil || bookOnly.token != "" || bookOnly.webPath() != "/?book="+bookID {
		t.Fatal("QR книги должен сохранить переход до ручного ввода токена")
	}
	manual, err := parsePairing(" 172.18.1.27:8080 ", token)
	if err != nil || manual.origin.String() != "http://172.18.1.27:8080" || manual.webPath() != "/" || manual.token != token {
		t.Fatal("ручной ввод адреса локальной сети не распознан")
	}
}

func TestPairingRejectsOtherOriginsAndAmbiguousCodes(t *testing.T) {
	token := strings.Repeat("z", 43)
	for _, raw := range []string{
		"https://example.org/",
		"http://8.8.8.8/",
		"http://185.0.0.1/",
		"http://127.0.0.1:4333/",
		"http://169.254.169.254/",
		"http://0.0.0.0/",
		"http://[::ffff:192.168.0.4]/",
		"http://192.168.0.4:0/",
		"http://user:secret@192.168.0.4/",
		"http://192.168.0.4/a",
		"javascript:void(0)",
		"http://192.168.0.4/?book=not-id",
		"http://192.168.0.4/?page=10",
		"http://192.168.0.4/?access=" + token,
		"http://192.168.0.4/#access=" + token + "&access=" + token,
		"http://192.168.0.4/#access=short",
	} {
		if _, err := parsePairing(raw, ""); err == nil {
			t.Errorf("недопустимый адрес принят: %s", strings.Split(raw, "#")[0])
		}
	}
}

func TestAccountSetupUsesCompanionHTTPSAddress(t *testing.T) {
	for from, want := range map[string]string{
		"http://192.168.20.46:7410":  "https://192.168.20.46:7411",
		"http://192.168.20.46:30000": "https://192.168.20.46:30001",
		"https://192.168.20.46:7411": "https://192.168.20.46:7411",
	} {
		pair, err := parsePairing(from, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := accountSetupAddress(pair.origin); got != want || pair.origin.String() != from {
			t.Fatalf("форма входа: из %s получен %s вместо %s", from, got, want)
		}
	}
}
