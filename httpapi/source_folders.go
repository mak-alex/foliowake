package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	"libreshelf/catalog"
	"libreshelf/source"
)

type sourceFolderSummary struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func hasBrowsableFolders(def source.Definition) bool {
	return def.Enabled && def.Recursive && def.Kind == "files" && def.Path != "" && len(def.INPXFolders) > 0
}

func sourceFolderSummaries(def source.Definition) []sourceFolderSummary {
	if !hasBrowsableFolders(def) {
		return nil
	}
	folders := make([]sourceFolderSummary, 0, len(def.INPXFolders))
	labels := source.INPXFolderLabels(def.INPXFolders)
	for i, folder := range def.INPXFolders {
		folders = append(folders, sourceFolderSummary{ID: source.StableKey(folder), Label: labels[i]})
	}
	return folders
}

func applySourceFolder(w http.ResponseWriter, r *http.Request, values url.Values, sources []source.Definition) (*http.Request, bool) {
	ids := values["folder_id"]
	parents := values["source_id"]
	if len(ids) != 1 || !catalog.ValidProfileID(ids[0]) || len(parents) != 1 || parents[0] == "" {
		failure(w, errors.New("для подпапки укажите один source_id и один корректный folder_id"))
		return nil, false
	}
	for _, def := range sources {
		if def.ID != parents[0] || !hasBrowsableFolders(def) {
			continue
		}
		for _, folder := range def.INPXFolders {
			if source.StableKey(folder) == ids[0] {
				ctx, err := catalog.WithLocalFolderScope(r.Context(), def, folder)
				if err == nil {
					return r.WithContext(ctx), true
				}
				break
			}
		}
	}
	http.NotFound(w, r)
	return nil, false
}
