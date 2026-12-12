package fb2

import (
	"strings"
	"testing"
)

func TestEditionFingerprintUsesVersionBodyAndIllustrations(t *testing.T) {
	const original = `<FictionBook xmlns:l="http://www.w3.org/1999/xlink"><description><title-info><book-title>Первый заголовок</book-title></title-info><document-info><id>id-1</id><version>1.0</version></document-info></description><body><section><p>Книжный   текст</p><image l:href="#pict"/><p><strong>a</strong> <strong>x</strong></p></section></body><binary id="pict" content-type="image/png">AQID</binary></FictionBook>`
	fingerprint := func(value string) [32]byte {
		t.Helper()
		result, err := EditionFingerprint(t.Context(), strings.NewReader(value))
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	start := fingerprint(original)
	same := strings.NewReplacer("Первый заголовок", "Переизданный заголовок", "Книжный   текст", "Книжный текст", "AQID", "AQ\nID").Replace(original)
	if start != fingerprint(same) {
		t.Fatal("поиск издания зависит от заголовка каталога или форматирования XML")
	}
	for _, change := range [][2]string{{"1.0", "1.1"}, {"AQID", "AQIE"}, {"Книжный", "Другой"}, {"</strong> <strong>", "</strong><strong>"}} {
		if start == fingerprint(strings.Replace(original, change[0], change[1], 1)) {
			t.Fatalf("значимое различие издания пропущено: %s", change[0])
		}
	}
}
