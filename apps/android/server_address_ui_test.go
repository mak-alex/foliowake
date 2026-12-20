package main

import (
	"net/url"
	"testing"

	"libreshelf-android/internal/platformandroid"
)

func TestServerAddressEditPreservesDraftAndExplicitSubmit(t *testing.T) {
	origin, _ := url.Parse("https://192.168.1.12:7411")
	app := &mobileApp{address: origin.String(), linked: pairing{origin: origin}, credentials: accountForm{Invite: "invite", Code: "123456"}, needsCode: true, mode: "account", message: "previous"}
	if app.applyServerAddressEdit(platformandroid.ServerAddressEdit{Address: "discarded"}) || app.address != origin.String() || app.credentials.Code != "123456" || app.linked.origin != origin || app.message != "previous" || !app.needsCode {
		t.Fatal("cancel changed the address or authentication state")
	}
	if app.applyServerAddressEdit(platformandroid.ServerAddressEdit{Accepted: true, Address: origin.String()}) || app.credentials.Code != "123456" || app.message != "previous" {
		t.Fatal("confirming the same address reset authentication")
	}
	if app.applyServerAddressEdit(platformandroid.ServerAddressEdit{Accepted: true, Submitted: true, Address: "https://192.168.1.13:7411"}) || app.credentials.Invite != "" || app.linked.origin != nil || app.needsCode || app.message != "" || app.address != "https://192.168.1.13:7411" {
		t.Fatal("address edit did not retain the existing account validation rules")
	}
	app.mode = "device"
	if app.applyServerAddressEdit(platformandroid.ServerAddressEdit{Accepted: true, Address: "https://192.168.1.14:7411"}) {
		t.Fatal("confirming a draft started a connection without an explicit submit")
	}
	if !app.applyServerAddressEdit(platformandroid.ServerAddressEdit{Accepted: true, Submitted: true, Address: app.address}) {
		t.Fatal("explicit device submit was discarded")
	}
}
