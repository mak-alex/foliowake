package main

import (
	"io"
	"net/http"

	"github.com/egoist/mygo"
)

func readerImmersive(w http.ResponseWriter, r *http.Request) {
	readerSystemBars(w, r, mygo.SystemBars.SetHidden)
}

func readerAppearance(w http.ResponseWriter, r *http.Request) {
	readerSystemBars(w, r, func(eink bool) {
		style := mygo.BarStyleAuto
		if eink {
			style = mygo.BarStyleDark
		}
		mygo.SystemBars.SetStyle(style)
	})
}

func readerSystemBars(w http.ResponseWriter, r *http.Request, apply func(bool)) {
	if r.Header.Get("X-LibreShelf-Client") != "android" {
		http.Error(w, "Доступ запрещён", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 5))
	if err != nil || string(body) != "true" && string(body) != "false" {
		http.Error(w, "Некорректное состояние режима чтения", http.StatusBadRequest)
		return
	}
	apply(string(body) == "true")
	w.WriteHeader(http.StatusNoContent)
}
