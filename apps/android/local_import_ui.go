package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"libreshelf-android/internal/bookimportandroid"
	"libreshelf/book"
)

type localImportMode int

const (
	importFiles localImportMode = iota
	importFolder
	importDownloads
	importStorage
)

type localImportReport struct {
	added, duplicates, skipped int
	limited                    bool
	lastID                     string
	err                        error
}

func (r localImportReport) counts() string {
	return fmt.Sprintf("Добавлено: %d\nУже в библиотеке: %d\nПропущено: %d", r.added, r.duplicates, r.skipped)
}

func (a *mobileApp) pickLocalBooks(mode localImportMode) {
	if a.importing || a.switching || a.deviceConnecting || a.session == nil {
		return
	}
	a.importing = true
	session := a.session
	go func() {
		ctx, cancel := context.WithCancel(session.ctx)
		defer cancel()
		var selection bookimportandroid.Selection
		var pickErr error
		if mode == importDownloads || mode == importStorage {
			selection, pickErr = bookimportandroid.Shared(ctx, mode == importDownloads)
		} else {
			selection, pickErr = bookimportandroid.Pick(ctx, mode == importFolder)
		}
		defer selection.Cleanup()

		var progress *mygo.Window
		var status string
		if pickErr == nil && selection.SharedRoot != "" {
			mygo.RunOnMain(func() {
				if a.session != session || ctx.Err() != nil || a.recoveryWindow != nil {
					cancel()
					return
				}
				status = "Ищем книги в памяти устройства…"
				progress = mygo.NewWindow(mygo.WindowOptions{Title: "Импорт книг", Hidden: true, Content: ui.View(func(c *ui.Context) {
					c.Root().Background(c.Theme().Background)
					ui.Column(c).Fill().Padding(20).Gap(14).Children(func() {
						ui.Text(c, status)
						ui.Button(c, "Остановить импорт").OnClick(func() { progress.Pop() })
					})
				})})
				progress.OnClosed(cancel)
				a.library.Push(progress)
			})
		}

		var result localImportReport
		if pickErr == nil && selection.Selected {
			result = session.importSelection(ctx, selection, func(result localImportReport) {
				if progress == nil || ctx.Err() != nil {
					return
				}
				message := result.counts()
				progress.Update(func() { status = message })
			})
		}
		mygo.RunOnMain(func() {
			a.importing = false
			if progress != nil && !progress.IsDestroyed() {
				progress.Pop()
			}
			if a.session != session || session.ctx.Err() != nil || a.recoveryWindow != nil {
				return
			}
			title, message := "Импорт книг", ""
			switch {
			case pickErr != nil:
				title, message = "Не удалось открыть файлы", pickErr.Error()
			case !selection.Selected:
				return
			case errors.Is(result.err, context.Canceled):
				message = "Импорт остановлен.\n\n" + result.counts()
			case result.added+result.duplicates+result.skipped == 0 && !result.limited && result.err == nil:
				message = "В выбранном месте нет книг FB2, EPUB, MOBI, AZW3, KF8, комиксов CBR и CBZ или архивов ZIP."
			case mode == importFiles && result.added == 1 && result.duplicates == 0 && result.skipped == 0 && !result.limited:
				_ = a.library.Page().LoadURL(session.appOrigin() + "/?details=" + url.QueryEscape(result.lastID))
				return
			default:
				message = result.counts()
				if result.err != nil {
					message += "\n\n" + result.err.Error()
				}
			}
			if result.limited {
				message += "\n\nДостигнут предел размера, количества файлов или глубины поиска."
			}
			parent := a.library
			go func() {
				_, _ = mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageInfo, Title: title, Message: message})
			}()
		})
	}()
}

func (s *readerSession) importSelection(ctx context.Context, selection bookimportandroid.Selection, update func(localImportReport)) localImportReport {
	out := localImportReport{skipped: selection.Skipped, limited: selection.Limited}
	var processed int
	var totalBytes int64
	var batchFull bool
	lastUpdate := time.Now()
	shared := selection.SharedRoot != ""
	fail := func(err error) {
		if out.err == nil {
			out.err = err
		}
		out.skipped++
	}
	visit := func(file bookimportandroid.File) bool {
		if ctx.Err() != nil {
			return false
		}
		if !shared {
			info, err := os.Stat(file.Path)
			if err != nil {
				fail(err)
				return true
			}
			if processed >= 200 || totalBytes > 512<<20-info.Size() {
				out.limited = true
				batchFull = true
				return false
			}
			processed++
			totalBytes += info.Size()
		}
		id, duplicate, err := s.importLocalBook(ctx, file.Path, file.Name, book.Metadata{})
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			fail(err)
		} else if duplicate {
			out.duplicates++
		} else {
			out.lastID = id
			out.added++
		}
		if update != nil && time.Since(lastUpdate) >= 350*time.Millisecond {
			update(out)
			lastUpdate = time.Now()
		}
		return true
	}
	input := func(file bookimportandroid.File) bool {
		if ctx.Err() != nil {
			return false
		}
		if !strings.EqualFold(filepath.Ext(file.Name), ".zip") {
			return visit(file)
		}
		skipped, limited, err := eachLocalZIPBook(ctx, file.Path, visit)
		out.skipped += skipped
		out.limited = out.limited || limited
		if err != nil && ctx.Err() == nil {
			fail(err)
		}
		return ctx.Err() == nil && !batchFull
	}
	if shared {
		skipped, limited, err := eachSharedBook(ctx, selection.SharedRoot, s.local.deviceDir, input)
		out.skipped += skipped
		out.limited = out.limited || limited
		if err != nil && out.err == nil {
			out.err = err
		}
	} else {
		for _, file := range selection.Files {
			if !input(file) {
				break
			}
		}
	}
	if ctx.Err() != nil {
		out.err = ctx.Err()
	}
	return out
}
