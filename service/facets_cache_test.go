package service

import (
	"context"
	"testing"
	"time"

	"libreshelf/catalog"
)

func TestFacetCacheSeparatesScopesAndInvalidatesDuringRefresh(t *testing.T) {
	var app App
	calls := int64(0)
	load := func(context.Context) (catalog.Facets, error) {
		calls++
		return catalog.Facets{Total: calls}, nil
	}
	owner := facetCacheKey{profile: "owner"}
	guest := facetCacheKey{scope: "shared-books"}
	get := func(key facetCacheKey, want int64) {
		t.Helper()
		got, err := app.cachedFacets(t.Context(), key, time.Minute, load)
		if err != nil || got.Total != want {
			t.Fatalf("фасеты для %+v: %d, %v, ожидалось %d", key, got.Total, err, want)
		}
	}
	get(owner, 1)
	get(guest, 2)
	get(facetCacheKey{scope: "different-sources"}, 3)
	get(owner, 1)
	get(guest, 2)
	app.invalidateFacets()
	if _, err := app.cachedFacets(t.Context(), guest, time.Minute, func(ctx context.Context) (catalog.Facets, error) {
		app.invalidateFacets()
		return load(ctx)
	}); err != nil {
		t.Fatal(err)
	}
	get(guest, 5)
}

func TestReadingFacetInvalidationLeavesOtherScopesAndDiscardsInFlightResult(t *testing.T) {
	var app App
	owner := facetCacheKey{}
	member := facetCacheKey{profile: "member"}
	guest := facetCacheKey{scope: "shared-books"}
	calls := int64(0)
	load := func(context.Context) (catalog.Facets, error) {
		calls++
		return catalog.Facets{Total: calls}, nil
	}
	get := func(key facetCacheKey, want int64) {
		t.Helper()
		got, err := app.cachedFacets(t.Context(), key, time.Minute, load)
		if err != nil || got.Total != want {
			t.Fatalf("фасеты для %+v: %d, %v, ожидалось %d", key, got.Total, err, want)
		}
	}
	get(member, 1)
	get(guest, 2)
	old, err := app.cachedFacets(t.Context(), owner, time.Minute, func(context.Context) (catalog.Facets, error) {
		app.invalidateProfileFacets(owner.profile)
		get(owner, 3)
		return catalog.Facets{Total: 99}, nil
	})
	if err != nil || old.Total != 99 {
		t.Fatalf("неверный результат начатого запроса: %+v, %v", old, err)
	}
	get(owner, 3)
	get(member, 1)
	get(guest, 2)
}

type facetWaitingContext struct {
	context.Context
	waiting chan struct{}
}

func (ctx facetWaitingContext) Done() <-chan struct{} {
	select {
	case ctx.waiting <- struct{}{}:
	default:
	}
	return ctx.Context.Done()
}

func TestFacetCacheWaiterCanRetryACancelledLoad(t *testing.T) {
	var app App
	key := facetCacheKey{scope: "shared-books"}
	first, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_, _ = app.cachedFacets(first, key, time.Minute, func(ctx context.Context) (catalog.Facets, error) {
			close(started)
			<-ctx.Done()
			return catalog.Facets{}, ctx.Err()
		})
	}()
	<-started
	ctx := facetWaitingContext{Context: t.Context(), waiting: make(chan struct{}, 1)}
	recovered := make(chan bool, 1)
	go func() {
		value, err := app.cachedFacets(ctx, key, time.Minute, func(context.Context) (catalog.Facets, error) {
			return catalog.Facets{Total: 7}, nil
		})
		recovered <- err == nil && value.Total == 7
	}()
	select {
	case <-ctx.waiting:
	case <-recovered:
		t.Fatal("общие фасеты рассчитываются повторно во время первого запроса")
	case <-time.After(2 * time.Second):
		t.Fatal("не запущено ожидание первого запроса")
	}
	cancel()
	<-exited
	select {
	case ok := <-recovered:
		if !ok {
			t.Fatal("отмена первого запроса сломала получение фасетов")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("получение фасетов не возобновилось")
	}
}
