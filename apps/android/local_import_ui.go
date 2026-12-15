package main

import (
	"context"
	"errors"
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
	importReceived
)

type localImportReport struct {
	added, duplicates, skipped int
	limited                    bool
	lastID                     string
	err                        error
}

func (a *mobileApp) receivedBooks() {
	a.receivedPending = true
	a.drainReceivedBooks()
}

func (a *mobileApp) drainReceivedBooks() {
	if !a.receivedPending || a.checkingReceived || a.importing || a.switching || a.deviceConnecting || a.session == nil || a.recoveryWindow != nil {
		return
	}
	a.receivedPending = false
	a.checkingReceived = true
	session := a.session
	go func() {
		check, stop := context.WithTimeout(session.ctx, 2*time.Second)
		available := bookimportandroid.HasReceived(check)
		stop()
		mygo.RunOnMain(func() {
			a.checkingReceived = false
			switch {
			case !available || a.session != session:
				a.drainReceivedBooks()
			case a.importing || a.switching || a.deviceConnecting || a.recoveryWindow != nil:
				a.receivedPending = true
			default:
				a.pickLocalBooks(importReceived)
			}
		})
	}()
}

func (r localImportReport) receivedReaderID(selection bookimportandroid.Selection) string {
	if !selection.Multiple && len(selection.Files) == 1 && r.added+r.duplicates == 1 && r.skipped == 0 && r.err == nil && !r.limited {
		return r.lastID
	}
	return ""
}

func (a *mobileApp) pickLocalBooks(mode localImportMode) {
	if a.importing || a.switching || a.deviceConnecting || a.session == nil {
		return
	}
	a.importing = true
	language := a.nativeAndroidLanguage()
	tr := language.tr
	importTitle := tr("Импорт книг", "Import books", "Кітаптарды импорттау")
	session := a.session
	go func() {
		ctx, cancel := context.WithCancel(session.ctx)
		defer cancel()
		var progress *mygo.Window
		var status string
		showProgress := func(message string) {
			mygo.RunOnMain(func() {
				if a.session != session || ctx.Err() != nil || a.recoveryWindow != nil {
					cancel()
					return
				}
				status = message
				progress = mygo.NewWindow(mygo.WindowOptions{Title: importTitle, Hidden: true, Content: ui.View(func(c *ui.Context) {
					c.Root().Background(c.Theme().Background)
					ui.Column(c).Fill().Padding(20).Gap(14).Children(func() {
						if mode == importReceived {
							ui.Spinner(c)
						}
						ui.Text(c, status)
						ui.Button(c, tr("Остановить импорт", "Stop import", "Импорттауды тоқтату")).OnClick(func() { progress.Pop() })
					})
				})})
				progress.OnClosed(cancel)
				a.library.Push(progress)
			})
		}

		var selection bookimportandroid.Selection
		var pickErr error
		switch mode {
		case importReceived:
			showProgress(tr("Читаем полученный файл…", "Reading the received file…", "Алынған файл оқылып жатыр…"))
			selection, pickErr = bookimportandroid.Receive(ctx)
		case importDownloads, importStorage:
			selection, pickErr = bookimportandroid.Shared(ctx, mode == importDownloads)
		default:
			selection, pickErr = bookimportandroid.Pick(ctx, mode == importFolder)
		}
		defer selection.Cleanup()
		if pickErr == nil && selection.SharedRoot != "" {
			showProgress(tr("Ищем книги в памяти устройства…", "Looking for books on this device…", "Құрылғыдан кітаптар ізделіп жатыр…"))
		}

		var result localImportReport
		if pickErr == nil && selection.Selected {
			if mode == importReceived && progress != nil {
				progress.Update(func() {
					status = tr("Сохраняем полученные книги в библиотеку…", "Saving received books to your library…", "Алынған кітаптар кітапханаға сақталып жатыр…")
				})
			}
			result = session.importSelection(ctx, mode, selection, func(result localImportReport) {
				if progress == nil || ctx.Err() != nil {
					return
				}
				message := result.counts(language)
				progress.Update(func() { status = message })
			})
		}
		cancelled := errors.Is(ctx.Err(), context.Canceled)
		mygo.RunOnMain(func() {
			a.importing = false
			if mode == importReceived && selection.Selected {
				a.receivedPending = true
			}
			showSummary := false
			defer func() {
				if !showSummary {
					a.drainReceivedBooks()
				}
			}()
			if progress != nil && !progress.IsDestroyed() {
				progress.Pop()
			}
			if a.session != session || session.ctx.Err() != nil || a.recoveryWindow != nil {
				return
			}
			title, message := importTitle, ""
			switch {
			case mode == importReceived && cancelled:
				message = tr("Импорт остановлен.", "Import stopped.", "Импорттау тоқтатылды.") + "\n\n" + result.counts(language)
			case pickErr != nil:
				title, message = tr("Не удалось открыть файлы", "Could not open files", "Файлдарды ашу мүмкін болмады"), language.importError(pickErr)
			case !selection.Selected:
				return
			case mode == importReceived && result.receivedReaderID(selection) != "":
				if err := a.library.Page().LoadURL(session.appOrigin() + "/?book=" + url.QueryEscape(result.lastID)); err == nil {
					return
				}
				message = tr("Книга сохранена. Откройте её из библиотеки.", "The book was saved. Open it from the library.", "Кітап сақталды. Оны кітапханадан ашыңыз.")
			case mode == importReceived && result.added+result.duplicates == 0 && result.err == nil && !result.limited:
				message = tr("Полученный файл не удалось прочитать. Проверьте доступ к файлу и формат книги.", "Could not read the received file. Check access and the book format.", "Алынған файлды оқу мүмкін болмады. Файлға кіру рұқсатын және кітап пішімін тексеріңіз.")
			case errors.Is(result.err, context.Canceled):
				message = tr("Импорт остановлен.", "Import stopped.", "Импорттау тоқтатылды.") + "\n\n" + result.counts(language)
			case result.added+result.duplicates+result.skipped == 0 && !result.limited && result.err == nil:
				message = tr("В выбранном месте нет поддерживаемых книг.", "No supported books were found here.", "Бұл жерден қолдау көрсетілетін кітаптар табылмады.")
			case mode == importFiles && result.added == 1 && result.duplicates == 0 && result.skipped == 0 && !result.limited:
				_ = a.library.Page().LoadURL(session.appOrigin() + "/?details=" + url.QueryEscape(result.lastID))
				return
			default:
				message = result.counts(language)
				if result.err != nil {
					message += "\n\n" + language.importError(result.err)
				}
			}
			if result.limited {
				message += "\n\n" + tr("Достигнут предел размера, количества файлов или глубины поиска.", "The size, file count, or folder depth limit was reached.", "Өлшем, файл саны немесе қалта тереңдігі шегіне жетті.")
			}
			parent := a.library
			showSummary = true
			go func() {
				_, _ = mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageInfo, Title: title, Message: message})
				mygo.RunOnMain(a.drainReceivedBooks)
			}()
		})
	}()
}

func (s *readerSession) importSelection(ctx context.Context, mode localImportMode, selection bookimportandroid.Selection, update func(localImportReport)) localImportReport {
	out := localImportReport{skipped: selection.Skipped, limited: selection.Limited}
	var processed int
	var totalBytes int64
	var batchFull bool
	lastUpdate := time.Now()
	shared := selection.SharedRoot != ""
	reuseDownload := mode == importReceived && !selection.Multiple && len(selection.Files) == 1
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
		id, duplicate, err := s.importLocalBook(ctx, file.Path, file.Name, book.Metadata{}, reuseDownload)
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			fail(err)
		} else {
			out.lastID = id
			if duplicate {
				out.duplicates++
			} else {
				out.added++
			}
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
