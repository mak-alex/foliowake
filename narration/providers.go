package narration

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

var externalModels = []struct{ id, name string }{
	{"shtorm-slow-q8", "Shtorm Slow Q8"},
	{"shtorm-fast-q8", "Shtorm Fast Q8"},
	{"mat", "Mat-TTS"},
	{"silero", "Silero v5.6"},
	{"gigaedge", "GigaEdge"},
}

var voiceName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,47}$`)

type provider struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Voices  []Voice  `json:"voices"`
	key     string
}

func (e *Engine) providers() []provider {
	var installed []provider
	for _, model := range externalModels {
		path := filepath.Join(e.root, "providers", model.id+".json")
		if !installedFile(path) {
			continue
		}
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(file, 16<<10))
		_ = file.Close()
		var current provider
		if err != nil || json.Unmarshal(raw, &current) != nil || !filepath.IsAbs(current.Command) ||
			!installedFile(current.Command) || len(current.Voices) == 0 || len(current.Voices) > 64 {
			continue
		}
		current.key = fmt.Sprintf("%s-%x", model.id, sha256.Sum256(raw))
		seen := map[string]bool{}
		valid := true
		for i := range current.Voices {
			voice := &current.Voices[i]
			if !voiceName.MatchString(voice.ID) || seen[voice.ID] || voice.Label == "" || len(voice.Label) > 100 ||
				voice.Language != "ru" && voice.Language != "en" || voice.Gender != "" && voice.Gender != "female" && voice.Gender != "male" {
				valid = false
				break
			}
			seen[voice.ID] = true
			voice.ID = model.id + ":" + voice.ID
			voice.Model = model.name
		}
		if valid {
			installed = append(installed, current)
		}
	}
	return installed
}
