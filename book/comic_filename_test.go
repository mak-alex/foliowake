package book

import (
	"slices"
	"testing"
)

func TestInferComicFilename(t *testing.T) {
	tests := []struct {
		title                 string
		folders               []string
		series, volume, issue string
		index                 float64
	}{
		{"Лунный порт № 02А — Над рекой", nil, "Лунный порт", "", "02А", 0},
		{"Moon Keep Vol. 002 #2.5 - Arrival", []string{"Moon Keep"}, "Moon Keep", "2", "2.5", 2.5},
		{"Moon Keep том 000 #0", nil, "Moon Keep", "0", "0", 0},
		{"Moon Keep 009", []string{"(2024) Moon_Keep"}, "(2024) Moon_Keep", "", "009", 9},
		{"Moon Keep 009", []string{"(2016) Moon_Keep"}, "(2016) Moon_Keep", "", "009", 9},
		{"Moon-Keep 003B - An outer voyage", []string{"Volume 003", "Moon Keep"}, "Moon Keep", "3", "003B", 0},
		{"#005", []string{"Vol 3", "Moon Keep"}, "Moon Keep", "3", "005", 5},
		{"Moon Keep Year Two 002", []string{"Year Two", "Moon Keep"}, "Moon Keep — Year Two", "", "002", 2},
		{"Moon Keep Year Three #002", []string{"Year Three", "Moon Keep"}, "Moon Keep — Year Three", "", "002", 2},
		{"Moon Keep: Origins #01", []string{"Moon Keep"}, "Moon Keep: Origins", "", "01", 1},
		{"Moon Keeper 008", []string{"Moon Keep"}, "", "", "", 0},
		{"Moon Keep 008", []string{"Downloads"}, "", "", "", 0},
		{"Moon Keep 2024", []string{"Moon Keep"}, "", "", "", 0},
		{"Moon Keep (2025 Annual)", []string{"(2024) Moon Keep"}, "", "", "", 0},
		{"Moon Keep v2 #003", []string{"Vol 1", "Moon Keep"}, "", "", "", 0},
		{"Moon Keep #02-03", []string{"Moon Keep"}, "", "", "", 0},
		{"Moon Keep #02 and #03", []string{"Moon Keep"}, "", "", "", 0},
		{"Moon Keep 02 - 03", []string{"Moon Keep"}, "", "", "", 0},
		{"#005", []string{"Downloads"}, "", "", "", 0},
		{"2024 001", []string{"2024"}, "", "", "", 0},
	}
	for _, tc := range tests {
		t.Run(tc.title, func(t *testing.T) {
			m := InferComicFilename(tc.title, tc.folders...)
			if m.Title != tc.title || m.Series != tc.series || m.SeriesVolume != tc.volume || m.SeriesNumber != tc.issue || m.SeriesIndex != tc.index {
				t.Fatalf("метаданные %q в %v: %+v", tc.title, tc.folders, m)
			}
		})
	}
}

func TestComicFilenameAmbiguity(t *testing.T) {
	for _, tc := range []struct {
		title   string
		folders []string
		reason  string
		volumes []string
	}{
		{"Moon Keep v2 #003", []string{"Vol 1", "Moon Keep"}, ComicVolumeConflict, []string{"2", "1"}},
		{"Moon Keep #003", []string{"Vol 1", "Moon Keep Vol 2"}, ComicVolumeConflict, []string{"1", "2"}},
		{"Moon Keep #02-03", nil, ComicIssueRange, nil},
		{"Moon Keep 02-03", []string{"Moon Keep"}, ComicIssueRange, nil},
		{"Moon Keep #02 and #03", nil, ComicMultipleIssues, nil},
		{"Moon Keep 2024", []string{"Moon Keep"}, "", nil},
		{"Moon Keeper 08", []string{"Moon Keep"}, "", nil},
		{"Moon Keep #02 #special", []string{"Moon Keep"}, "", nil},
	} {
		t.Run(tc.title, func(t *testing.T) {
			m, ambiguity := InspectComicFilename(tc.title, nil, tc.folders...)
			if tc.reason == "" && ambiguity == nil {
				return
			}
			if ambiguity == nil || ambiguity.Reason != tc.reason || !slices.Equal(ambiguity.Volumes, tc.volumes) {
				t.Fatalf("неверное объяснение: %+v", ambiguity)
			}
			if m.Title != tc.title || m.Series != "" || m.SeriesVolume != "" || m.SeriesNumber != "" {
				t.Fatalf("неоднозначные сведения сохранены: %+v", m)
			}
		})
	}
}

func TestComicSeriesAliasesAreCompleteNames(t *testing.T) {
	rules := []ComicSeriesAlias{
		{Variant: "Звёздная стража", Series: "Star Guard"},
		{Variant: "Orion Vol 2", Series: "Дальний берег"},
	}
	if err := ValidateComicSeriesAliases(rules); err != nil {
		t.Fatal(err)
	}
	aliases := CompileComicSeriesAliases(rules)
	for _, tc := range []struct {
		name          string
		folders       []string
		series, issue string
		volume        string
	}{
		{"Звёздная—стража Vol 2 002", nil, "Star Guard", "002", "2"},
		{"Star Guard 003", []string{"Звёздная стража"}, "Star Guard", "003", ""},
		{"#0004", []string{"Звёздная стража"}, "Star Guard", "0004", ""},
		{"Звёздная стража Deluxe #002", nil, "Звёздная стража Deluxe", "002", ""},
		{"Звёздная стража 2024", nil, "", "", ""},
		{"Orion Vol 2 007", nil, "Дальний берег", "007", ""},
		{"Orion Vol 2 Vol 3 #7", nil, "Дальний берег", "7", "3"},
		{"Orion Vol 2 #007", []string{"Vol 3", "Orion Vol 2"}, "Дальний берег", "007", "3"},
	} {
		m, issue := InspectComicFilename(tc.name, aliases, tc.folders...)
		if issue != nil || m.Series != tc.series || m.SeriesNumber != tc.issue || m.SeriesVolume != tc.volume {
			t.Fatalf("Имя %q: %+v, %+v", tc.name, m, issue)
		}
	}
	_, conflict := InspectComicFilename("Звёздная стража Vol 2 #002", aliases, "Star Guard Vol 1")
	if conflict == nil || conflict.Reason != ComicVolumeConflict {
		t.Fatalf("Вариант названия скрыл конфликт томов: %+v", conflict)
	}
	for _, invalid := range [][]ComicSeriesAlias{
		{{Variant: "Saga", Series: "Saga!"}},
		{{Variant: "Saga", Series: "First"}, {Variant: "SAGA!", Series: "Second"}},
		{{Variant: "Saga", Series: "First"}, {Variant: "First", Series: "Second"}},
		{{Variant: "Saga", Series: "First"}, {Variant: "Epic", Series: "FIRST"}},
		{{Variant: "", Series: "First"}},
	} {
		if ValidateComicSeriesAliases(invalid) == nil {
			t.Fatalf("Разрешено неоднозначное соответствие: %+v", invalid)
		}
	}
}
