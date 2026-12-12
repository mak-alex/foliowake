package tui

import (
	"context"
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

type monochromeScreen struct{ *observedScreen }

func (monochromeScreen) Colors() int { return 0 }

func TestMonochromeFocusAndSelectionWithRealBooks(t *testing.T) {
	for _, mode := range []string{"monochrome", "colorless-terminal"} {
		t.Run(mode, func(t *testing.T) {
			app, _ := newApp(t)
			if mode == "monochrome" {
				settings := app.Config()
				settings.Appearance.Theme = mode
				if err := app.SaveSettings(settings); err != nil {
					t.Fatal(err)
				}
			}
			const title = "Янтарный второй том"
			const passage = "Текст второго тома для проверки фокуса."
			path := filepath.Join(t.TempDir(), title+".txt")
			if err := os.WriteFile(path, []byte(passage), 0600); err != nil {
				t.Fatal(err)
			}
			entry := source.Entry{SourceID: "local", Key: "monochrome", Format: "txt", Availability: "present", Location: source.Locator{Path: path}, Metadata: book.Metadata{Title: title, Language: "ru"}}
			if err := app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 0); err != nil {
				t.Fatal(err)
			}
			id := catalog.ID(entry.SourceID, entry.Key)
			opened, err := app.OpenBook(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "highlight", Color: "green", Position: book.Position{ContentID: opened.ContentID, Quote: passage}}); err != nil {
				t.Fatal(err)
			}
			app.Reader.CloseSession(opened.ID)

			s := newObserved(150, 30)
			var screen tcell.Screen = s
			if mode == "colorless-terminal" {
				screen = monochromeScreen{s}
			}
			type frame struct {
				color                               string
				main, nav, first, second, highlight bool
			}
			frames := make(chan frame, 32)
			s.capture = func(cells []tcell.SimCell, w, _ int, text string) {
				if !strings.Contains(text, title) {
					return
				}
				has := func(x, y int, attr tcell.AttrMask) bool {
					_, _, attributes := cells[y*w+x].Style.Decompose()
					return attributes&attr != 0
				}
				state := frame{main: has(23, 5, tcell.AttrUnderline), nav: has(4, 5, tcell.AttrUnderline), first: has(24, 7, tcell.AttrReverse), second: has(24, 9, tcell.AttrReverse), highlight: strings.Contains(text, "▎"+passage)}
				for index, c := range cells {
					fg, bg, _ := c.Style.Decompose()
					if fg != tcell.ColorDefault || bg != tcell.ColorDefault {
						state.color = fmt.Sprintf("(%d, %d) %q: %v / %v", index%w, index/w, string(c.Runes), fg, bg)
						break
					}
				}
				select {
				case frames <- state:
				default:
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- RunScreen(ctx, app, screen) }()
			await := func(match func(frame) bool) {
				t.Helper()
				deadline := time.NewTimer(3 * time.Second)
				defer deadline.Stop()
				for {
					select {
					case state := <-frames:
						if state.color != "" {
							t.Fatalf("монохромный кадр содержит заданные приложением цвета: %s", state.color)
						}
						if match(state) {
							return
						}
					case <-deadline.C:
						t.Fatal("не появился ожидаемый фокус, выбор или маркер выделения")
					}
				}
			}
			await(func(f frame) bool { return f.main && !f.nav && f.first && !f.second })
			s.key(tcell.KeyTab)
			await(func(f frame) bool { return f.nav && !f.main })
			s.key(tcell.KeyBacktab)
			s.key(tcell.KeyDown)
			await(func(f frame) bool { return f.main && !f.first && f.second })
			s.key(tcell.KeyEnter)
			await(func(f frame) bool { return f.highlight })
			s.key(tcell.KeyCtrlQ)
			if err := waitDone(t, done); err != nil {
				t.Fatal(err)
			}
		})
	}
}
