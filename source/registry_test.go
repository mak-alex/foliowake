package source

import (
	"context"
	"testing"
)

type sampleProvider struct{}

func (sampleProvider) Kind() string { return "sample" }
func (sampleProvider) Scan(ctx context.Context, def Definition, yield func(Entry) error) error {
	return yield(Entry{SourceID: SourceID(def, "sample"), Key: "one"})
}

func TestRegistryDispatchAndIdentity(t *testing.T) {
	r := NewRegistry(sampleProvider{})
	if err := r.Register(sampleProvider{}); err == nil {
		t.Fatal("повторная регистрация принята")
	}
	if _, err := r.Get("missing"); err == nil {
		t.Fatal("неизвестный источник принят")
	}
	var e Entry
	if err := r.Scan(context.Background(), Definition{ID: "fixed", Kind: "sample"}, func(entry Entry) error { e = entry; return nil }); err != nil {
		t.Fatal(err)
	}
	if e.SourceID != "fixed" || e.Key != "one" {
		t.Fatalf("неверная диспетчеризация: %+v", e)
	}
	if StableKey("ab", "c") == StableKey("a", "bc") {
		t.Fatal("неоднозначное составление ключа")
	}
}
