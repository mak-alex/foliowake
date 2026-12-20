package service

import (
	"context"
	"encoding/hex"
	"errors"
	"libreshelf/catalog"
	"libreshelf/jobs"
	"slices"
	"strings"
	"sync"
	"time"
)

type pdfOCRKey struct {
	profile string
	book    string
}

type pdfOCRJob struct {
	contentID string
	id        string
}

type pdfOCRState struct {
	mu        sync.Mutex
	jobs      map[pdfOCRKey]pdfOCRJob
	languages []string
	checkedAt time.Time
}

// PDFOCRStatus сообщает доступные языки и состояние распознавания текущего PDF.
type PDFOCRStatus struct {
	Languages []string       `json:"languages"`
	Job       *jobs.Snapshot `json:"job,omitempty"`
	Ready     bool           `json:"ready"`
}

func (a *App) pdfOCRTarget(ctx context.Context, id string) (catalog.TextTarget, string, error) {
	target, indexed, err := a.Catalog.PDFTextTarget(ctx, id)
	if err == nil && target.Location.URL != "" {
		err = errors.New("сначала сохраните PDF в библиотеке")
	}
	return target, indexed, err
}

func (a *App) pdfOCRLanguages(ctx context.Context) []string {
	a.pdfOCR.mu.Lock()
	defer a.pdfOCR.mu.Unlock()
	if time.Since(a.pdfOCR.checkedAt) >= 15*time.Second {
		languages, err := a.Reader.PDFOCRLanguages(ctx)
		if ctx.Err() == nil {
			a.pdfOCR.checkedAt = time.Now()
			a.pdfOCR.languages = nil
			if err == nil {
				a.pdfOCR.languages = languages
				if slices.Contains(languages, "en") && slices.Contains(languages, "ru") {
					a.pdfOCR.languages = append(a.pdfOCR.languages, "ru+en")
				}
			}
		}
	}
	return append([]string{}, a.pdfOCR.languages...)
}

func (a *App) pdfOCRJobLocked(key pdfOCRKey, contentID string) (jobs.Snapshot, bool) {
	record, ok := a.pdfOCR.jobs[key]
	if !ok || contentID != "" && record.contentID != contentID {
		return jobs.Snapshot{}, false
	}
	job, err := a.Jobs.Get(record.id)
	return job, err == nil
}

func pdfOCRActive(job jobs.Snapshot) bool {
	return job.State == "queued" || job.State == "running" || job.State == "paused"
}

func (a *App) pdfOCRStatus(ctx context.Context, indexed, contentID, revision string) (PDFOCRStatus, error) {
	value := PDFOCRStatus{Languages: a.pdfOCRLanguages(ctx)}
	if indexed == "" || indexed != contentID || revision == "" {
		return value, nil
	}
	ready, err := a.Reader.PDFOCRReady(ctx, indexed, revision)
	value.Ready = ready
	return value, err
}

// PDFOCR возвращает состояние только для книги, доступной текущему профилю.
func (a *App) PDFOCR(ctx context.Context, id, contentID string) (PDFOCRStatus, error) {
	target, indexed, err := a.pdfOCRTarget(ctx, id)
	if err != nil {
		return PDFOCRStatus{}, err
	}
	value, err := a.pdfOCRStatus(ctx, indexed, contentID, target.OCRRevision)
	if err != nil {
		return PDFOCRStatus{}, err
	}
	a.pdfOCR.mu.Lock()
	defer a.pdfOCR.mu.Unlock()
	if job, found := a.pdfOCRJobLocked(pdfOCRKey{catalog.ProfileID(ctx), id}, contentID); found {
		value.Job = &job
	}
	return value, nil
}

// StartPDFOCR закрепляет ожидаемую версию PDF и ставит распознавание в ограниченную очередь.
func (a *App) StartPDFOCR(ctx context.Context, id, contentID, language string) (PDFOCRStatus, error) {
	target, indexed, err := a.pdfOCRTarget(ctx, id)
	if err != nil {
		return PDFOCRStatus{}, err
	}
	hash, err := hex.DecodeString(strings.TrimPrefix(contentID, "sha256:"))
	if err != nil || !strings.HasPrefix(contentID, "sha256:") || len(hash) != 32 {
		return PDFOCRStatus{}, errors.New("откройте PDF повторно для проверки его версии")
	}
	value, err := a.pdfOCRStatus(ctx, indexed, contentID, target.OCRRevision)
	if err != nil {
		return PDFOCRStatus{}, err
	}
	if !slices.Contains(value.Languages, language) {
		return PDFOCRStatus{}, errors.New("язык распознавания недоступен")
	}
	key := pdfOCRKey{catalog.ProfileID(ctx), id}
	a.pdfOCR.mu.Lock()
	defer a.pdfOCR.mu.Unlock()
	for trackedKey, record := range a.pdfOCR.jobs {
		current, err := a.Jobs.Get(record.id)
		if err != nil {
			delete(a.pdfOCR.jobs, trackedKey)
			continue
		}
		if !pdfOCRActive(current) {
			continue
		}
		if trackedKey != key {
			return PDFOCRStatus{}, errors.New("на сервере уже распознаётся PDF. Дождитесь завершения и повторите запрос")
		}
		if record.contentID != contentID {
			return PDFOCRStatus{}, errors.New("предыдущая версия PDF ещё распознаётся")
		}
		value.Job = &current
		return value, nil
	}
	job, err := a.Jobs.Submit("pdf-ocr", "Распознавание PDF", "", func(ctx context.Context, p *jobs.Progress) error {
		ctx = catalog.WithProfile(ctx, key.profile)
		draft, err := a.Reader.RecognizePDF(ctx, target.Location, contentID, language, func(processed, total int) error {
			if err := p.CheckpointContext(ctx); err != nil {
				return err
			}
			p.ReportLocalized("pdf-ocr", int64(processed), int64(total), "Распознавание страниц", "Recognizing pages", "Беттерді тану")
			return nil
		})
		if err != nil {
			return err
		}
		if draft.Revision == "" {
			p.ReportLocalized("pdf-ocr-no-text", int64(draft.Pages), int64(draft.Pages), "Распознано 0 слов", "Recognized 0 words", "0 сөз танылды")
			return nil
		}
		parts, err := textParts(ctx, draft.Document)
		if err != nil {
			return err
		}
		saved, err := a.Catalog.SavePDFOCRIndex(ctx, target, draft.ContentID, draft.Revision, parts)
		if err == nil && !saved {
			err = errors.New("версия PDF изменилась до сохранения поискового индекса")
		}
		return err
	})
	if err != nil {
		return PDFOCRStatus{}, err
	}
	if a.pdfOCR.jobs == nil {
		a.pdfOCR.jobs = make(map[pdfOCRKey]pdfOCRJob)
	}
	a.pdfOCR.jobs[key] = pdfOCRJob{contentID: contentID, id: job.ID}
	value.Job = &job
	return value, nil
}

// CancelPDFOCR отменяет задание для указанной версии книги текущего профиля.
func (a *App) CancelPDFOCR(ctx context.Context, id, contentID string) (PDFOCRStatus, error) {
	if contentID == "" {
		return PDFOCRStatus{}, errors.New("укажите версию PDF")
	}
	if _, _, err := a.pdfOCRTarget(ctx, id); err != nil {
		return PDFOCRStatus{}, err
	}
	key := pdfOCRKey{catalog.ProfileID(ctx), id}
	a.pdfOCR.mu.Lock()
	job, found := a.pdfOCRJobLocked(key, contentID)
	var err error
	if found && pdfOCRActive(job) {
		err = a.Jobs.Control(job.ID, "cancel")
	}
	a.pdfOCR.mu.Unlock()
	if err != nil {
		return PDFOCRStatus{}, err
	}
	return a.PDFOCR(ctx, id, contentID)
}
