package httpapi

import (
	"errors"
	"net/http"
	"slices"

	"libreshelf/config"
	"libreshelf/source"
)

const (
	lanReaderPolicyPath = "/api/v1/lan-reader/sources"
	lanReaderPolicyGet  = "GET " + lanReaderPolicyPath
	lanReaderPolicyPut  = "PUT " + lanReaderPolicyPath
	lanReaderPolicyFlag = "X-LibreShelf-LAN-Reader-Policy"
)

func (h *handler) lanReaderPolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var input struct {
			Selected []string `json:"selected"`
		}
		if err := decode(w, r, &input); err != nil {
			failure(w, err)
			return
		}
		if input.Selected == nil {
			failure(w, errors.New("укажите список источников для гостевого чтения"))
			return
		}
		err := h.app.Settings.Update(func(cfg *config.Config) error {
			available := make(map[string]bool)
			for _, def := range cfg.Sources {
				if eligibleLANReaderSource(def) {
					available[def.ID] = true
				}
			}
			for _, id := range input.Selected {
				if !available[id] {
					return errors.New("источник недоступен для гостевого чтения или указан дважды")
				}
				delete(available, id)
			}
			cfg.LANReaderSources = input.Selected
			return nil
		})
		if err != nil {
			failure(w, err)
			return
		}
	}
	cfg := h.app.Config()
	response := struct {
		Sources  []source.Definition `json:"sources"`
		Selected []string            `json:"selected"`
	}{Sources: []source.Definition{}, Selected: []string{}}
	for _, def := range cfg.Sources {
		if !eligibleLANReaderSource(def) {
			continue
		}
		response.Sources = append(response.Sources, lanReaderSourceSummary(def))
		// В профилях без сохранённого выбора действует прежний доступ к активным источникам.
		if cfg.LANReaderSources == nil || slices.Contains(cfg.LANReaderSources, def.ID) {
			response.Selected = append(response.Selected, def.ID)
		}
	}
	respond(w, response)
}
