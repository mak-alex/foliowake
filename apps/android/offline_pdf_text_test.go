package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/egoist/mygo"
)

func TestPDFReadErrorPreservesDiagnostics(t *testing.T) {
	for _, test := range []struct {
		err  error
		code string
	}{
		{&mygo.NativeError{Code: "Deadline", Message: "Истекло время обработки PDF"}, "pdf_timeout"},
		{&mygo.NativeError{Code: "Busy", Message: "Очередь отображения PDF занята"}, "pdf_busy"},
		{&mygo.NativeError{Code: "Limit", Message: "Недостаточно памяти для отображения страницы PDF"}, "pdf_memory"},
		{&mygo.NativeError{Code: "NoMethod", Message: "Неизвестная операция PDF"}, "pdf_operation"},
		{&mygo.NativeError{Code: "PDF", Message: "unexpected diagnostic"}, "pdf_text"},
		{context.DeadlineExceeded, "pdf_timeout"},
		{errors.New("raw diagnostic"), "pdf_text"},
	} {
		err := fmt.Errorf("extract: %w", test.err)
		w := httptest.NewRecorder()
		pdfReadError(w, err)
		var body map[string]string
		if e := json.NewDecoder(w.Body).Decode(&body); e != nil || w.Code != http.StatusUnprocessableEntity || body["code"] != test.code || body["error"] != err.Error() {
			t.Errorf("%v: status %d, body %v, decode %v", err, w.Code, body, e)
		}
	}
}
