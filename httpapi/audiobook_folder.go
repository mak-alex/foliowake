package httpapi

import (
	"errors"
	"net/http"
	"path/filepath"

	"libreshelf/format/audio"
	"libreshelf/service"
)

const (
	audiobookFolderRoute = "POST /api/v1/imports/audiobook-folder"
	audiobookFolderFlag  = "X-LibreShelf-Audiobook-Folder"
)

func (h *handler) importAudiobookFolder(w http.ResponseWriter, r *http.Request) {
	if !h.canManageLocalSource(r) {
		authError(w, http.StatusForbidden, "audiobook_folder_owner", errors.New("импорт папки MP3 доступен владельцу в защищённом подключении"))
		return
	}
	var input struct {
		SourceID     string `json:"source_id"`
		Path         string `json:"path"`
		Title        string `json:"title"`
		Playlist     string `json:"playlist"`
		Confirmation string `json:"confirmation"`
	}
	if err := decode(w, r, &input); err != nil {
		failure(w, err)
		return
	}
	var out struct {
		Preview audio.FolderPlan      `json:"preview"`
		Book    *service.ImportedBook `json:"book,omitempty"`
	}
	var err error
	if h.mobile {
		out.Preview, out.Book, err = h.app.ImportSourceAudiobookFolder(r.Context(), input.SourceID, input.Path, input.Title, input.Playlist, input.Confirmation)
	} else if !filepath.IsAbs(input.Path) {
		err = errors.New("укажите абсолютный путь к папке MP3")
	} else {
		out.Preview, out.Book, err = h.app.ImportAudiobookFolder(r.Context(), input.Path, input.Title, input.Playlist, input.Confirmation)
	}
	result(w, out, err)
}
