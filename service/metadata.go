package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/metadata"
	"libreshelf/metadata/fantlab"
)

// MetadataLookup задаёт временные параметры запроса. Пустое значение удаляет соответствующий критерий.
type MetadataLookup struct {
	Title, Author, ISBN *string
}

type MetadataMatches struct {
	Items    []metadata.Candidate `json:"items"`
	Warnings []string             `json:"warnings,omitempty"`
}

type candidateMatch struct {
	id        string
	candidate metadata.Candidate
}

type cachedCandidates struct {
	items    []candidateMatch
	warnings []string
	at       time.Time
}

type metadataSearchKey struct {
	bookID      string
	query       [32]byte
	interactive bool
}

type candidateCache struct {
	mu    sync.Mutex
	items map[metadataSearchKey]cachedCandidates
}

// MetadataCandidates сохраняет установленный поисковый контракт для фонового получения по ISBN.
func (a *App) MetadataCandidates(ctx context.Context, id string) ([]metadata.Candidate, error) {
	result, err := a.searchMetadata(ctx, id, MetadataLookup{}, false)
	return result.Items, err
}

// SearchMetadata ищет предложения для пользователя без изменения сохранённых сведений о книге.
func (a *App) SearchMetadata(ctx context.Context, id string, lookup MetadataLookup) (MetadataMatches, error) {
	return a.searchMetadata(ctx, id, lookup, true)
}

func (lookup MetadataLookup) apply(m book.Metadata) (book.Metadata, error) {
	for _, item := range []struct {
		value *string
		limit int
		name  string
	}{
		{lookup.Title, 256, "название"}, {lookup.Author, 192, "автор"}, {lookup.ISBN, 64, "ISBN"},
	} {
		if item.value != nil && (!utf8.ValidString(*item.value) ||
			utf8.RuneCountInString(*item.value) > item.limit || strings.ContainsFunc(*item.value, unicode.IsControl)) {
			return m, fmt.Errorf("недопустимое значение поля поиска «%s»", item.name)
		}
	}
	if lookup.Title != nil {
		m.Title = strings.TrimSpace(*lookup.Title)
	}
	if lookup.Author != nil {
		m.Authors = nil
		if name := strings.TrimSpace(*lookup.Author); name != "" {
			m.Authors = []string{name}
		}
	}
	if lookup.ISBN != nil {
		m.ISBN = strings.TrimSpace(*lookup.ISBN)
		if m.ISBN != "" && metadata.ISBN(m.ISBN) == "" {
			return m, errors.New("ISBN должен содержать корректные 10 или 13 знаков")
		}
	}
	return m, nil
}

func (a *App) searchMetadata(ctx context.Context, id string, lookup MetadataLookup, interactive bool) (MetadataMatches, error) {
	if !a.Config().Network.AllowRemoteMetadata {
		return MetadataMatches{}, errors.New("разрешите внешние метаданные в настройках сети")
	}
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return MetadataMatches{}, err
	}
	m, err := lookup.apply(record.Metadata)
	if err != nil {
		return MetadataMatches{}, err
	}
	if interactive && strings.TrimSpace(m.Title) == "" && len(m.Authors) == 0 && metadata.ISBN(m.ISBN) == "" {
		return MetadataMatches{}, errors.New("укажите название, автора или ISBN для поиска")
	}
	query, _ := json.Marshal([]string{m.Title, strings.Join(m.Authors, "\\x00"), m.ISBN, m.Language})
	key := metadataSearchKey{bookID: id, query: sha256.Sum256(query), interactive: interactive}
	a.candidates.mu.Lock()
	cached, ok := a.candidates.items[key]
	a.candidates.mu.Unlock()
	if ok && len(cached.warnings) == 0 && time.Since(cached.at) < 10*time.Minute {
		return cached.response(), nil
	}
	var matches cachedCandidates
	var failures error
	succeeded := false
	for _, provider := range a.Metadata.All() {
		if provider.ID() == "fantlab" && (!interactive || !fantlab.Supports(m)) {
			continue
		}
		request, cancel := context.WithTimeout(ctx, 12*time.Second)
		items, err := provider.Search(request, m)
		cancel()
		if ctx.Err() != nil {
			return MetadataMatches{}, ctx.Err()
		}
		if err == nil {
			succeeded = true
		} else {
			if !interactive {
				return MetadataMatches{}, err
			}
			warning := fmt.Errorf("%s: %w", provider.ID(), err)
			failures = errors.Join(failures, warning)
			matches.warnings = append(matches.warnings, warning.Error())
		}
		for _, candidate := range items {
			choiceID := candidate.ID
			if interactive {
				// Идентификатор относится к содержанию предложения, а не к последнему запросу данного окна.
				data, _ := json.Marshal(candidate)
				hash := sha256.Sum256(data)
				choiceID = "result-" + hex.EncodeToString(hash[:16])
			}
			matches.items = append(matches.items, candidateMatch{id: choiceID, candidate: candidate})
		}
	}
	if !succeeded && len(matches.items) == 0 && failures != nil {
		return MetadataMatches{}, failures
	}
	matches.at = time.Now()
	a.candidates.mu.Lock()
	if _, replacing := a.candidates.items[key]; !replacing && len(a.candidates.items) >= 128 {
		var oldest metadataSearchKey
		var at time.Time
		for key, value := range a.candidates.items {
			if at.IsZero() || value.at.Before(at) {
				oldest, at = key, value.at
			}
		}
		delete(a.candidates.items, oldest)
	}
	a.candidates.items[key] = matches
	a.candidates.mu.Unlock()
	return matches.response(), nil
}

func (entry cachedCandidates) response() MetadataMatches {
	result := MetadataMatches{Items: make([]metadata.Candidate, 0, len(entry.items)), Warnings: entry.warnings}
	for _, match := range entry.items {
		candidate := match.candidate
		candidate.ID = match.id
		result.Items = append(result.Items, candidate)
	}
	return result
}

func (a *App) metadataCandidate(bookID, candidateID string) (metadata.Candidate, error) {
	a.candidates.mu.Lock()
	defer a.candidates.mu.Unlock()
	var candidate metadata.Candidate
	var newest time.Time
	any := false
	for key, entry := range a.candidates.items {
		if key.bookID != bookID || time.Since(entry.at) > 30*time.Minute {
			continue
		}
		any = true
		if entry.at.After(newest) {
			for _, match := range entry.items {
				if match.id == candidateID {
					candidate, newest = match.candidate, entry.at
					break
				}
			}
		}
	}
	if !newest.IsZero() {
		return candidate, nil
	}
	if !any {
		return metadata.Candidate{}, errors.New("список предложений устарел; повторите поиск")
	}
	return metadata.Candidate{}, errors.New("предложение не найдено")
}

// CandidateCover проксирует обложку подтверждённого предложения без произвольного URL от клиента.
func (a *App) CandidateCover(ctx context.Context, bookID, candidateID string) ([]byte, string, error) {
	if !a.Config().Network.AllowRemoteMetadata {
		return nil, "", errors.New("внешние метаданные отключены")
	}
	candidate, err := a.metadataCandidate(bookID, candidateID)
	if err != nil {
		return nil, "", err
	}
	return a.loadCandidateCover(ctx, candidate)
}

func (a *App) loadCandidateCover(ctx context.Context, candidate metadata.Candidate) ([]byte, string, error) {
	provider, err := a.Metadata.Get(candidate.Provider)
	if err != nil {
		return nil, "", err
	}
	return provider.Cover(ctx, candidate)
}

// SetManualCover сохраняет обложку из локального файла и фиксирует её в истории книги.
func (a *App) SetManualCover(ctx context.Context, id string, data []byte) (catalog.Record, error) {
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return record, err
	}
	if int64(len(data)) > int64(a.Config().Storage.MaxResourceMB)<<20 {
		return record, errors.New("обложка превышает допустимый размер")
	}
	mime, err := metadata.CoverMIME(data)
	if err != nil {
		return record, fmt.Errorf("не удалось прочитать изображение: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return record, err
	}
	path := filepath.Join(a.DataDir, "overrides", "covers", id+"-"+catalog.NewID()+".cover")
	if err := atomicWrite(path, data); err != nil {
		return record, err
	}
	expired, err := a.Catalog.TrackDetails(ctx, id, func(current catalog.Record) catalog.DetailsChange {
		return catalog.DetailsChange{Cover: &catalog.CoverChange{Path: path, MIME: mime, Source: "manual"}}
	})
	if err != nil {
		_ = os.Remove(path)
		return record, err
	}
	a.removeExpiredBookCovers(id, expired)
	return a.Catalog.Get(ctx, id)
}

// ApplyMetadata применяет только явно выбранные поля и закрепляет результат ручного решения.
func (a *App) ApplyMetadata(ctx context.Context, id, candidateID string, fields []string) (catalog.Record, error) {
	if !a.Config().Network.AllowRemoteMetadata {
		return catalog.Record{}, errors.New("внешние метаданные отключены")
	}
	candidate, err := a.metadataCandidate(id, candidateID)
	if err != nil {
		return catalog.Record{}, err
	}
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return record, err
	}
	switch candidate.Kind {
	case metadata.KindRelatedEdition:
		return record, errors.New("связь издания с произведением не подтверждена")
	case metadata.KindCollection:
		if len(fields) != 1 || fields[0] != "cover" {
			return record, errors.New("для сборника можно явно выбрать только обложку")
		}
	}
	if len(fields) == 0 {
		fields = []string{"description", "cover"}
	}
	_, coverWanted, err := candidateDetails(record.Metadata, candidate, fields)
	if err != nil {
		return record, err
	}
	var cover *catalog.CoverChange
	if coverWanted {
		data, mime, err := a.loadCandidateCover(ctx, candidate)
		if err != nil {
			return record, err
		}
		if err := ctx.Err(); err != nil {
			return record, err
		}
		path := filepath.Join(a.DataDir, "overrides", "covers", id+"-"+catalog.NewID()+".cover")
		if err = atomicWrite(path, data); err != nil {
			return record, err
		}
		cover = &catalog.CoverChange{Path: path, MIME: mime, Source: candidate.SourceURL}
	}
	expired, err := a.Catalog.TrackDetails(ctx, id, func(current catalog.Record) catalog.DetailsChange {
		change, _, _ := candidateDetails(current.Metadata, candidate, fields)
		change.Cover = cover
		return change
	})
	if err != nil {
		if cover != nil {
			_ = os.Remove(cover.Path)
		}
		return record, err
	}
	a.removeExpiredBookCovers(id, expired)
	a.invalidateFacets()
	return a.Catalog.Get(ctx, id)
}

func (a *App) removeExpiredBookCovers(id string, expired []string) {
	for _, path := range expired {
		name := filepath.Base(path)
		if a.pinnedCover(path) && (name == id+".cover" || strings.HasPrefix(name, id+"-") && strings.HasSuffix(name, ".cover")) {
			_ = os.Remove(path)
		}
	}
}

// UndoMetadata восстанавливает доступные сведения и обложку из истории пользовательской операции.
func (a *App) UndoMetadata(ctx context.Context, id, revisionID string) (catalog.Record, error) {
	record, err := a.Catalog.UndoMetadata(ctx, id, revisionID, func(path string) error {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return errors.New("прежняя обложка недоступна")
		}
		return nil
	})
	if err == nil {
		a.invalidateFacets()
	}
	return record, err
}

func candidateDetails(base book.Metadata, candidate metadata.Candidate, fields []string) (catalog.DetailsChange, bool, error) {
	selected := false
	coverWanted := false
	for _, field := range fields {
		switch field {
		case "title":
			if candidate.Metadata.Title != "" {
				base.Title = candidate.Metadata.Title
				selected = true
			}
		case "authors":
			if len(candidate.Metadata.Authors) > 0 {
				base.Authors = candidate.Metadata.Authors
				selected = true
			}
		case "language":
			if candidate.Metadata.Language != "" && candidate.Metadata.Language != "und" {
				base.Language = candidate.Metadata.Language
				selected = true
			}
		case "description":
			if candidate.Metadata.Description != "" {
				base.Description = candidate.Metadata.Description
				selected = true
			}
		case "isbn":
			if candidate.Metadata.ISBN != "" {
				base.ISBN = candidate.Metadata.ISBN
				selected = true
			}
		case "publisher":
			if candidate.Metadata.Publisher != "" {
				base.Publisher = candidate.Metadata.Publisher
				selected = true
			}
		case "year":
			if candidate.Metadata.Year != "" {
				base.Year = candidate.Metadata.Year
				selected = true
			}
		case "cover":
			coverWanted = candidate.CoverURL != ""
		default:
			return catalog.DetailsChange{}, false, fmt.Errorf("поле %q не допускается", field)
		}
	}
	if !selected {
		return catalog.DetailsChange{}, coverWanted, nil
	}
	return catalog.DetailsChange{Metadata: &base, Manual: true, MetadataSource: candidate.SourceURL}, coverWanted, nil
}

func (a *App) stageCachedCover(ctx context.Context, id string, data []byte, mime, origin string) (*catalog.CoverChange, error) {
	path, err := a.Covers.Put(ctx, id+"-"+catalog.NewID(), data, mime)
	if err != nil {
		return nil, err
	}
	return &catalog.CoverChange{Path: path, MIME: mime, Source: origin}, nil
}

func (a *App) autoMetadata(ctx context.Context, id string) error {
	if !a.Config().Network.AllowRemoteMetadata {
		return nil
	}
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return err
	}
	if record.Metadata.ISBN == "" || record.MetadataState == "manual" || (record.Metadata.Description != "" && record.CoverPath != "") {
		return nil
	}
	candidates, err := a.MetadataCandidates(ctx, id)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		if !candidate.ExactISBN || candidate.Confidence < .95 {
			continue
		}
		if record.Metadata.Language != "" && record.Metadata.Language != "und" && candidate.Metadata.Language != "" && candidate.Metadata.Language != "und" && record.Metadata.Language != candidate.Metadata.Language {
			continue
		}
		m := record.Metadata
		change := catalog.DetailsChange{}
		if m.Description == "" && candidate.Metadata.Description != "" {
			m.Description = candidate.Metadata.Description
			change.Metadata = &m
			change.MetadataSource = candidate.SourceURL
		}
		if record.CoverPath == "" && candidate.CoverURL != "" {
			data, mime, err := a.loadCandidateCover(ctx, candidate)
			if err != nil {
				return err
			}
			change.Cover, err = a.stageCachedCover(ctx, id, data, mime, candidate.SourceURL)
			if err != nil {
				return err
			}
		}
		return a.Catalog.ApplyObservedDetails(ctx, record, change)
	}
	return nil
}

// MetadataProviderNames позволяет клиентам показывать реально подключённые расширения.
func (a *App) MetadataProviderNames() []string {
	items := []string{}
	for _, p := range a.Metadata.All() {
		items = append(items, p.ID())
	}
	return items
}

// ValidateMetadata сохраняет общие ограничения ручных правок для любого клиента.
func ValidateMetadata(m book.Metadata) error {
	if m.Title == "" {
		return errors.New("название обязательно")
	}
	if len(m.Description) > 2<<20 {
		return errors.New("описание превышает допустимый размер")
	}
	return nil
}
