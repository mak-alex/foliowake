package main

import (
	"reflect"
	"slices"
	"testing"
)

func TestMobileServerIPCExposesDesktopControls(t *testing.T) {
	service := reflect.TypeFor[mobileServerIPC]()
	var methods []string
	for index := range service.NumMethod() {
		methods = append(methods, service.Method(index).Name)
	}
	want := []string{"BookURL", "DeviceInviteQR", "InviteQR", "OwnerQR", "Start", "Status", "Stop"}
	if !slices.Equal(methods, want) {
		t.Fatalf("методы управления сервером: %v, нужны %v", methods, want)
	}
}
