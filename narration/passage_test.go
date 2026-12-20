package narration

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestRussianPronunciationCorpusPreparationMatchesOnlineAndOffline(t *testing.T) {
	var cases []struct {
		ID, Text, Prepared, Spoken string
	}
	raw, err := os.ReadFile("testdata/russian_utterances.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, sample := range cases {
		if sample.Prepared == "" {
			continue
		}
		checked++
		t.Run(sample.ID, func(t *testing.T) {
			plan := narrationPlan(Passage{Text: sample.Text}, "ru")
			if len(plan) != 1 || plan[0].Text != sample.Prepared {
				t.Errorf("настольный план синтеза: %+v, ожидалось %q", plan, sample.Prepared)
			}
			spoken := sample.Prepared
			if sample.Spoken != "" {
				spoken = sample.Spoken
			}
			if got := (&ShtormWords{}).Fragments(sample.Text); !reflect.DeepEqual(got, []string{spoken}) {
				t.Errorf("офлайн-фрагменты Shtorm: %q, ожидалось %q", got, spoken)
			}
		})
	}
	if checked == 0 {
		t.Fatal("в корпусе нет примеров для проверки нормализации")
	}
}

func TestNarrationPlanUsesDialogueAndNormalizedNumbers(t *testing.T) {
	passage := Passage{Text: "К 03.12.2026 рост составил 24%, т. е. больше нормы. — Не шуми! — прошептала Марина.", ParagraphEnd: true}
	plan := narrationPlan(passage, "ru")
	want := []utterance{
		{Text: "К третьему декабря две тысячи двадцать шестого года рост составил двадцать четыре процента, то есть больше нормы.", PauseMS: 185},
		{Text: "Не шуми!", Style: "whisper", Gender: "female", Speaker: "Марина", PauseMS: 220},
		{Text: "прошептала Марина.", PauseMS: 365},
	}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("план озвучивания: %+v", plan)
	}
	if got := normalizeRussian("12,5% 31.02.2026 мат. д."); got != "12,5% 31.02.2026 мат. д." {
		t.Fatalf("искажён неоднозначный текст %q", got)
	}
	voice := Voice{ID: "mat:ruslan", Model: "Mat-TTS", Language: "ru", Gender: "male"}
	available := []Voice{voice, {ID: "mat:masha", Model: voice.Model, Language: "ru", Gender: "female"}}
	if got := narratorVoice(voice, available, plan[1]); got != "mat:masha-whisper" {
		t.Fatalf("реплику читает %s", got)
	}
}

func TestSpeechConditioningKeepsExistingPause(t *testing.T) {
	data := make([]byte, 48000)
	for i := 0; i < 24000; i += 2 {
		binary.LittleEndian.PutUint16(data[i:], 8000)
	}
	pcm, sampleRate, err := pcm16(wavePCM(data, 24000))
	if err != nil || sampleRate != 24000 {
		t.Fatalf("не разбирается PCM %d: %v", sampleRate, err)
	}
	output, err := appendSpeech(nil, pcm, sampleRate, 185)
	if err != nil || len(output) != 24000+185*48 {
		t.Fatalf("неверная пауза: %d (%v)", len(output), err)
	}
	if middle := binary.LittleEndian.Uint16(output[12000:]); middle >= 8000 || middle == 0 {
		t.Fatalf("отсутствует выравнивание уровня: %d", middle)
	}
}
