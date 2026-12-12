package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/book"
)

func TestSavedPairingReopensWithoutBookLink(t *testing.T) {
	dir := t.TempDir()
	if empty, err := loadPairing(dir); err != nil || empty.origin != nil {
		t.Fatalf("новая установка не открылась без сервера: %v", err)
	}
	pair, err := parsePairing("192.168.20.46:7410/?book=0123456789abcdef0123456789abcdef&page=3", "1234567890123456789012345678901234567890123")
	if err != nil {
		t.Fatal(err)
	}
	if err := savePairing(dir, pair); err != nil {
		t.Fatal(err)
	}
	persisted, err := loadPairing(dir)
	if err != nil || persisted.origin.String() != pair.origin.String() || persisted.token != pair.token || persisted.book != "" || persisted.page != 0 {
		t.Fatal("повторный запуск не восстановил локальное подключение без старой ссылки на книгу")
	}
	path := filepath.Join(dir, "server.json")
	if err := os.WriteFile(path, []byte(`{"address":"https://example.com","token":"1234567890123456789012345678901234567890123"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if p, err := loadPairing(dir); err == nil || p.origin != nil {
		t.Fatal("повреждённая конфигурация разрешила нелокальный сервер")
	}
}

func TestOwnerHTTPSUpgradeReopensPreviousOfflineLibrary(t *testing.T) {
	const ownerToken = "fixtureOwnerTokenLongerThanTwentyFour"
	const bookID = "0123456789abcdef0123456789abcdef"
	const shelfID = "abcdef0123456789abcdef0123456789"
	const contents = "Книга владельца"
	pin := strings.Repeat("c", 64)
	files := pairingFiles{dir: t.TempDir()}
	parse := func(address, token string) pairing {
		t.Helper()
		pair, err := parsePairing(address, token)
		if err != nil {
			t.Fatal(err)
		}
		return pair
	}
	old := parse("http://192.168.1.3:7410", ownerToken)
	newPair := parse("https://192.168.1.3:7411/#pin="+pin+"&access="+ownerToken, "")
	client := lanClient()
	client.Transport.(*http.Transport).DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("тестовый сервер отключён")
	}
	open := func(pair pairing) *readerSession {
		t.Helper()
		session, err := newOfflineSession(t.Context(), pair, client, files.dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.close)
		return session
	}

	before := open(old)
	position := book.Position{Chapter: 2, Offset: 123, Fraction: .45, ContentID: "book-document"}
	note := `[{"text":"Личная заметка"}]`
	cached := localBook{Record: localRecord{ID: bookID, Format: "txt", Downloaded: true, State: recordState{Position: position, Status: "reading"}},
		Bytes: int64(len(contents)), Pending: true, Notes: []byte(note)}
	if err := os.WriteFile(filepath.Join(before.local.dir, localBookName(bookID, "txt")), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	before.local.mu.Lock()
	err := before.local.setLocked(bookID, cached)
	if err == nil {
		err = before.local.putShelfLocked(shelfID, &shelfSnapshot{
			Collection: localCollection{ID: shelfID, Name: "Личная полка"}, Revision: 1, Target: before.local.profileKey,
		})
	}
	before.local.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	before.close()

	newPair.keepConnectionCache(old)
	if err := files.save(newPair); err != nil {
		t.Fatal(err)
	}
	restoredPair, err := files.load()
	if err != nil || restoredPair.origin.String() != newPair.origin.String() || restoredPair.pin != pin || !restoredPair.ownerHTTPCache {
		t.Fatalf("Защищённое подключение не восстановилось: %v", err)
	}
	after := open(restoredPair)
	item, ok := after.local.get(bookID)
	if !ok || !item.Pending || item.Record.State.Position != position || string(item.Notes) != note {
		t.Fatal("Смена подключения потеряла офлайн-позицию или заметку")
	}
	after.local.mu.Lock()
	shelf := after.local.shelves[shelfID]
	after.local.mu.Unlock()
	if shelf.Collection.Name != "Личная полка" || shelf.Target != after.local.profileKey {
		t.Fatal("Смена подключения потеряла личную полку или её цель синхронизации")
	}
	if data, err := os.ReadFile(after.local.localPath(item)); err != nil || string(data) != contents {
		t.Fatalf("Смена подключения потеряла скачанную книгу: %v", err)
	}
	newPair.ownerHTTPCache = false
	newPair.keepConnectionCache(restoredPair)
	if !newPair.ownerHTTPCache {
		t.Fatal("Повторное подключение по тому же защищённому адресу потеряло кэш")
	}

	for _, other := range []pairing{
		parse("https://192.168.1.4:7411/#pin="+pin, ownerToken),
		parse("https://192.168.1.3:7412/#pin="+pin, ownerToken),
		parse("https://192.168.1.3:7411/#pin="+pin, "anotherFixtureOwnerTokenLongerThan24"),
		parse("https://192.168.1.3:7411", ownerToken),
		{origin: newPair.origin, pin: pin, token: ownerToken, accountID: "family", device: true},
		{origin: newPair.origin, pin: pin, token: ownerToken, accountID: "family"},
	} {
		other.keepConnectionCache(old)
		if other.ownerHTTPCache {
			t.Fatalf("Постороннее подключение получило кэш владельца: %s", other.origin)
		}
	}
}
