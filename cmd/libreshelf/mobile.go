package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"

	"libreshelf/mobilehost"
	"libreshelf/service"
)

func folioInkHelp(language cliLanguage) string {
	return language.tr(
		"FolioInk для BOOX Picco · https://mak-alex.github.io/folioink/ru/ · https://github.com/mak-alex/folioink/wiki/RU-FolioWake",
		"FolioInk for BOOX Picco · https://mak-alex.github.io/folioink/ · https://github.com/mak-alex/folioink/wiki/EN-FolioWake",
		"BOOX Picco құрылғысына арналған FolioInk · https://mak-alex.github.io/folioink/kk/ · https://github.com/mak-alex/folioink/wiki/KK-FolioWake",
	)
}

func serveMobile(ctx context.Context, app *service.App, address, apk string, browser *mobilehost.BrowserCertificate, lanWeb bool, language cliLanguage) error {
	tr := language.tr
	if address == "" {
		address = "0.0.0.0:7410"
	}
	listen, err := netip.ParseAddrPort(address)
	if err != nil || !listen.Addr().Is4() {
		return errors.New(tr(
			"укажите IPv4-адрес и порт домашнего сервера, например 192.168.1.10:7410",
			"specify an IPv4 address and port for the home server, such as 192.168.1.10:7410",
			"үй серверінің IPv4 мекенжайы мен портын көрсетіңіз, мысалы 192.168.1.10:7410",
		))
	}
	if apk == "" {
		apk = filepath.Join(app.DataDir, "programs", "LibreShelf-android-debug.apk")
	}
	host := mobilehost.New(ctx, app, apk, browser)
	defer host.Close()
	status, err := host.StartWithLANReader(listen.Addr().String(), int(listen.Port()), lanWeb)
	if err != nil {
		return err
	}
	if status.SecureURL == "" {
		return errors.New(status.SecureError)
	}
	fmt.Printf(tr(
		"Foliowake %s — %s\nАдрес обнаружения: %s\nSHA-256 сертификата Android: %s\nДанные: %s\n",
		"Foliowake %s — %s\nDiscovery address: %s\nAndroid certificate SHA-256: %s\nData: %s\n",
		"Foliowake %s — %s\nТабу мекенжайы: %s\nAndroid сертификатының SHA-256 хэші: %s\nДеректер: %s\n",
	),
		service.Version, status.SecureURL, status.URL, status.CertificateSHA256, app.DataDir)
	if status.FolioInkSHA256 != "" {
		fmt.Printf("FolioInk CA SHA-256: %s\n", status.FolioInkSHA256)
		fmt.Println(folioInkHelp(language))
	}
	if status.BrowserURL != "" {
		fmt.Printf(tr("Адрес для браузера: %s\n", "Browser address: %s\n", "Браузер мекенжайы: %s\n"), status.BrowserURL)
	}
	select {
	case <-ctx.Done():
		return nil
	case <-host.Done():
		if ctx.Err() != nil {
			return nil
		}
		if message := host.Status().Error; message != "" {
			return errors.New(message)
		}
		return errors.New(tr(
			"слушатель домашнего сервера остановлен",
			"home server listener stopped",
			"үй серверінің тыңдау қызметі тоқтады",
		))
	}
}
