package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/config"
)

func TestCLILanguage(t *testing.T) {
	for _, test := range []struct {
		name     string
		env      map[string]string
		language cliLanguage
		heading  string
	}{
		{"default", nil, "ru", "локальная библиотека"},
		{"english", map[string]string{"LANG": "en_US.UTF-8"}, "en", "local library"},
		{"kazakh", map[string]string{"LC_MESSAGES": "kk-KZ", "LANG": "ru_RU.UTF-8"}, "kk", "жергілікті кітапхана"},
		{"locale override", map[string]string{"LC_ALL": "ru_RU.UTF-8", "LC_MESSAGES": "en", "LANG": "kk"}, "ru", "локальная библиотека"},
		{"unsupported override", map[string]string{"LC_ALL": "C.UTF-8", "LANG": "en_US.UTF-8"}, "ru", "локальная библиотека"},
	} {
		t.Run(test.name, func(t *testing.T) {
			language := cliLanguageFromEnv(func(key string) string { return test.env[key] })
			if language != test.language {
				t.Fatalf("language = %q, want %q", language, test.language)
			}
			var output bytes.Buffer
			usage(&output, language)
			if !strings.Contains(output.String(), test.heading) {
				t.Fatalf("missing localized heading %q in %s", test.heading, output.String())
			}
			guide := "https://github.com/mak-alex/folioink/wiki/" + strings.ToUpper(string(test.language)) + "-FolioWake"
			for _, command := range []string{"libreshelf serve", "libreshelf check-update", "libreshelf restore", "FolioInk", guide} {
				if !strings.Contains(output.String(), command) {
					t.Fatalf("help omitted %q", command)
				}
			}
		})
	}
}

func TestCheckUpdateValidationLanguage(t *testing.T) {
	for _, test := range []struct {
		language cliLanguage
		message  string
	}{
		{"ru", "укажите --data PROFILE"},
		{"en", "specify --data PROFILE"},
		{"kk", "--data PROFILE көрсетіңіз"},
	} {
		t.Run(string(test.language), func(t *testing.T) {
			err := checkUpdate([]string{"--install"}, test.language)
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("validation error = %v, want %q", err, test.message)
			}
		})
	}
}

func TestDoctorUnavailableToolUsesCLILanguage(t *testing.T) {
	for _, test := range []struct{ locale, prefix string }{
		{"ru_RU.UTF-8", "недоступен: "},
		{"en_US.UTF-8", "unavailable: "},
		{"kk_KZ.UTF-8", "қолжетімсіз: "},
	} {
		t.Run(test.locale, func(t *testing.T) {
			t.Setenv("LC_ALL", test.locale)
			root := t.TempDir()
			cfg := config.Default()
			cfg.PDF.TextCommand = filepath.Join(root, "missing-pdftotext")
			settings, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "settings.json"), settings, 0600); err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(root, "doctor.json")
			previous := os.Args
			defer func() { os.Args = previous }()
			os.Args = []string{"libreshelf", "doctor", "--data", root, "--output", output}
			if err := run(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			var report struct {
				PDF map[string]string `json:"pdf"`
			}
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			value := report.PDF["pdftotext"]
			if !strings.HasPrefix(value, test.prefix) || !strings.Contains(value, "missing-pdftotext") {
				t.Fatalf("doctor pdftotext = %q, want prefix %q and original diagnostic", value, test.prefix)
			}
		})
	}
}
