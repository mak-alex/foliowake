package main

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestServerMigrationTextFollowsSupportedSystemLanguage(t *testing.T) {
	previous, err := parsePairing("http://192.168.50.21:7410", "synthetic-valid-token-for-test")
	if err != nil {
		t.Fatal(err)
	}
	_, invalidAddress := prepareServerMigration(t.Context(), t.Context(), &http.Client{}, previous, "http://192.168.50.37:7410")
	_, publicAddress := prepareServerMigration(t.Context(), t.Context(), &http.Client{}, previous, "https://8.8.8.8")
	if invalidAddress != errMigrationAddress || publicAddress != errMigrationAddress {
		t.Fatalf("не отклонён HTTP или публичный IP: %v, %v", invalidAddress, publicAddress)
	}
	for _, test := range []struct {
		preferred []string
		wantTitle string
		wantError string
	}{
		{[]string{"en-US", "ru-RU"}, "Change address", "private IPv4 address"},
		{[]string{"ru-RU", "kk-KZ"}, "Сменить адрес", "частным IPv4"},
		{[]string{"fr-FR", "kk-KZ"}, "Мекенжайды өзгерту", "Жеке IPv4 мекенжайы"},
		{[]string{"fr-FR"}, "Сменить адрес", "частным IPv4"},
	} {
		text := serverMigrationText(androidScreenLanguage(test.preferred))
		if text.title != test.wantTitle || !strings.Contains(text.connectionError(invalidAddress), test.wantError) ||
			text.connectionError(errServerKeyChanged) == text.connectionError(errMigrationProfile) {
			t.Fatalf("неверный перевод для %v: %+v", test.preferred, text)
		}
		fields := reflect.ValueOf(text)
		for i := range fields.NumField() {
			if strings.TrimSpace(fields.Field(i).String()) == "" {
				t.Fatalf("пропущен перевод поля %s для %v", fields.Type().Field(i).Name, test.preferred)
			}
		}
	}
}
