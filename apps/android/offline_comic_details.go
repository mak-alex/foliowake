package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/source"
	"libreshelf/web"
)

type comicProofRetry struct {
	id            string
	next, expires time.Time
}

type comicProofRejection struct {
	issue book.ComicIssueDetails
	until time.Time
}

func (s *readerSession) rememberComicProofRejection(id string, issue book.ComicIssueDetails) {
	if s.comicProofRejected == nil {
		s.comicProofRejected = make(map[string]comicProofRejection)
	}
	if _, exists := s.comicProofRejected[id]; !exists && len(s.comicProofRejected) >= 256 {
		var oldest string
		var expiry time.Time
		for key, rejected := range s.comicProofRejected {
			if oldest == "" || rejected.until.Before(expiry) {
				oldest, expiry = key, rejected.until
			}
		}
		delete(s.comicProofRejected, oldest)
	}
	s.comicProofRejected[id] = comicProofRejection{issue: issue, until: time.Now().Add(10 * time.Minute)}
}

func (s *readerSession) verifyOneComic(ids []string, details map[string]book.ComicIssueDetails) (int, bool) {
	for i, id := range ids {
		issue, hasIssue := details[id]
		saved, found := s.local.get(id)
		if !hasIssue || !found || !saved.Record.Downloaded || saved.Record.DeviceBook ||
			saved.Record.MetadataState == "manual" || !format.IsComic(saved.Record.Format) {
			continue
		}
		metadata := saved.Record.Metadata
		if fillComicDetails(&metadata, issue) {
			now := time.Now()
			if rejected := s.comicProofRejected[id]; rejected.issue == issue && now.Before(rejected.until) {
				continue
			}
			if s.comicProofRetry.id != id {
				s.comicProofRetry = comicProofRetry{id: id, expires: now.Add(40 * time.Second)}
			}
			if now.Before(s.comicProofRetry.expires) {
				if now.Before(s.comicProofRetry.next) {
					return i, true
				}
				if s.refreshDownloadedComic(saved, issue) && s.ctx.Err() == nil {
					s.comicProofRetry.next = time.Now().Add(5 * time.Second)
					return i, true
				}
			}
			s.comicProofRetry = comicProofRetry{}
			// Старый исходник не требует повторного чтения при каждой проверке сервера.
			if updated, found := s.local.get(id); found && s.ctx.Err() == nil {
				m := updated.Record.Metadata
				if fillComicDetails(&m, issue) {
					s.rememberComicProofRejection(id, issue)
				}
			}
			return i + 1, false
		}
	}
	return len(ids), false
}

func fillComicDetails(m *book.Metadata, issue book.ComicIssueDetails) bool {
	saved := m.ComicIssueDetails()
	hasNumber := saved.Number != "" || saved.Index != 0
	number := book.ComicIssueKey(issue.Number, issue.Index)
	if issue.Series == "" || number == "" ||
		saved.Series != "" && book.ComicSeriesNameKey(saved.Series) != book.ComicSeriesNameKey(issue.Series) ||
		saved.Volume != "" && issue.Volume != "" && saved.Volume != issue.Volume ||
		hasNumber && book.ComicIssueKey(saved.Number, saved.Index) != number {
		return false
	}
	if saved.Series == "" {
		m.Series = issue.Series
	}
	if saved.Volume == "" {
		m.SeriesVolume = issue.Volume
	}
	if !hasNumber {
		m.SeriesNumber, m.SeriesIndex = issue.Number, issue.Index
	}
	return saved != m.ComicIssueDetails()
}

// refreshDownloadedComic возвращает true для временного сбоя, пока исходник не опровергнут.
func (s *readerSession) refreshDownloadedComic(saved localBook, issue book.ComicIssueDetails) bool {
	l, id := s.local, saved.Record.ID
	ctx, cancel := context.WithTimeout(s.ctx, 6*time.Second)
	defer cancel()
	root, err := os.OpenRoot(l.dir)
	if err != nil {
		return false
	}
	defer root.Close()
	name := localBookName(id, saved.Record.Format)
	file, err := root.Open(name)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != saved.Bytes || saved.Bytes <= 0 || saved.Bytes > offlineBookBytes {
		return false
	}
	hash := sha256.New()
	count, err := io.Copy(hash, source.LimitReadCloser(ctx, file, saved.Bytes))
	if err != nil || count != saved.Bytes {
		return ctx.Err() != nil
	}
	proof := hex.EncodeToString(hash.Sum(nil))
	request, err := s.newRequest(ctx, http.MethodGet, "/api/v1/books/"+id, "", nil)
	if err != nil {
		return false
	}
	request.Header.Set(web.ComicContentProofHeader, proof)
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return true
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= http.StatusInternalServerError {
		return true
	}
	var verified localRecord
	if response.StatusCode != http.StatusOK || response.Header.Get(web.ComicContentProofHeader) != proof ||
		json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&verified) != nil ||
		verified.ID != id || verified.SourceID != saved.Record.SourceID || verified.Format != saved.Record.Format ||
		verified.Metadata.ComicIssueDetails() != issue {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	current, found := l.books[id]
	if !found || !current.Record.Downloaded || current.Record.DeviceBook || current.Record.MetadataState == "manual" ||
		current.Bytes != saved.Bytes || current.Record.SourceID != saved.Record.SourceID || current.Record.Format != saved.Record.Format {
		return false
	}
	now, err := root.Stat(name)
	if err != nil || !os.SameFile(info, now) || now.Size() != info.Size() || !now.ModTime().Equal(info.ModTime()) {
		return false
	}
	if fillComicDetails(&current.Record.Metadata, issue) {
		current.Record.SeriesGroup = source.ComicSeriesGroup(current.Record.Metadata, verified.SourceID, verified.Location)
		return l.setLockedContext(ctx, id, current) != nil
	}
	return false
}
