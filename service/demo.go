package service

import (
	"context"
	"libreshelf/demo"
	"libreshelf/jobs"
	"path/filepath"
)

// CreateDemo создаёт оригинальные документы и проводит их через обычные источники и индексатор.
func (a *App) CreateDemo() (jobs.Snapshot, error) {
	return a.Jobs.Submit("demo", "Создание первой полки", "", func(ctx context.Context, p *jobs.Progress) error {
		p.ReportLocalized("files", 0, 0, "Создание оригинальных демонстрационных документов", "Creating original demo documents", "Түпнұсқа демонстрациялық құжаттарды жасау")
		definitions, err := demo.Generate(ctx, filepath.Join(a.DataDir, "demo"))
		if err != nil {
			return err
		}
		for _, def := range definitions {
			if err = p.Checkpoint(); err != nil {
				return err
			}
			if _, err = a.SaveSource(def); err != nil {
				return err
			}
			if err = a.scan(ctx, def, p); err != nil {
				return err
			}
			ids, err := a.Catalog.Unenriched(ctx, def.ID, 100)
			if err != nil {
				return err
			}
			for i, id := range ids {
				if err = p.Checkpoint(); err != nil {
					return err
				}
				p.ReportLocalized("metadata", int64(i), int64(len(ids)), "Подготовка демонстрационных обложек", "Preparing demo covers", "Демонстрациялық мұқабаларды дайындау")
				_ = a.enrichOne(ctx, id)
			}
		}
		a.invalidateFacets()
		p.ReportLocalized("completed", 20, 20, "Первая полка готова: книги, архивы, языки и все четыре формата", "The first shelf is ready: books, archives, languages and all four formats", "Бірінші сөре дайын: кітаптар, архивтер, тілдер және барлық төрт пішім")
		return nil
	})
}
