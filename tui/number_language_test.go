package tui

import (
	"strings"
	"testing"

	"libreshelf/jobs"
)

func TestTerminalLocalizedNumbersAndBookCounts(t *testing.T) {
	for _, tc := range []struct {
		language                    string
		units                       []string
		count, percentage, progress string
	}{
		{"ru", []string{"книг", "книга", "книги", "книг", "книг", "книга"}, "539\u00a0252", "12,5%", "125\u00a0000 / 1\u00a0000\u00a0000 · 12,5%"},
		{"en", []string{"books", "book", "books", "books", "books", "books"}, "539,252", "12.5%", "125,000 / 1,000,000 · 12.5%"},
		{"kk", []string{"кітап", "кітап", "кітап", "кітап", "кітап", "кітап"}, "539\u00a0252", "12,5%", "125\u00a0000 / 1\u00a0000\u00a0000 · 12,5%"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			screen := newObserved(120, 30)
			if err := screen.Init(); err != nil {
				t.Fatal(err)
			}
			defer screen.Fini()
			m := newModel(nil, screen, t.Context(), func() {})
			m.cfg.Appearance.Language = tc.language
			for i, count := range []int64{0, 1, 2, 5, 11, 21} {
				if got := m.bookCountUnit(count); got != tc.units[i] {
					t.Fatalf("%d books: %q, want %q", count, got, tc.units[i])
				}
			}
			if got := m.formatNumbers("%d", 539252); got != tc.count {
				t.Fatalf("large count: %q", got)
			}
			if got := m.formatNumbers("%.1f%%", 12.5); got != tc.percentage {
				t.Fatalf("percentage: %q", got)
			}
			m.page.Total = 539252
			if got := m.infoLine(); !strings.Contains(got, tc.count) {
				t.Fatalf("catalog count: %q", got)
			}
			m.view = jobsView
			m.jobList = []jobs.Snapshot{{Title: "Synthetic task", State: "running", Processed: 125000, Total: 1000000}}
			m.render()
			frame := waitFrame(t, screen, "Synthetic task")
			if !strings.Contains(frame, tc.progress) {
				t.Fatalf("job screen lacks %q: %s", tc.progress, frame)
			}
		})
	}
}
