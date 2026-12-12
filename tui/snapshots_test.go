package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/gdamore/tcell/v2"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type snapshotCell struct {
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Text       string `json:"text"`
	Foreground string `json:"foreground"`
	Background string `json:"background"`
	Bold       bool   `json:"bold,omitempty"`
}

type screenSnapshot struct {
	Kind   string         `json:"kind"`
	State  string         `json:"state"`
	Width  int            `json:"width"`
	Height int            `json:"height"`
	Text   string         `json:"text"`
	Cells  []snapshotCell `json:"cells"`
}

// TestSimulationSnapshotArtifacts сохраняет фактические ячейки экрана только по явному пути окружения.
func TestSimulationSnapshotArtifacts(t *testing.T) {
	directory := os.Getenv("LIBRESHELF_TUI_SNAPSHOT_DIR")
	if directory == "" {
		t.Skip("путь для необязательных снимков SimulationScreen не задан")
	}
	app, _ := newApp(t)
	screen := newObserved(110, 34)
	captures := make(chan screenSnapshot, 8)
	screen.capture = func(cells []tcell.SimCell, width, height int, text string) {
		snapshot := screenSnapshot{Kind: "tcell-simulation", Width: width, Height: height, Text: text, Cells: make([]snapshotCell, 0, len(cells))}
		for index, cell := range cells {
			foreground, background, attributes := cell.Style.Decompose()
			snapshot.Cells = append(snapshot.Cells, snapshotCell{X: index % width, Y: index / width, Text: string(cell.Runes), Foreground: snapshotColor(foreground), Background: snapshotColor(background), Bold: attributes&tcell.AttrBold != 0})
		}
		select {
		case captures <- snapshot:
		default:
			select {
			case <-captures:
			default:
			}
			select {
			case captures <- snapshot:
			default:
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- RunScreen(ctx, app, screen) }()
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, directory, "library", awaitSnapshot(t, captures, "Тестовая книга"))
	screen.key(tcell.KeyEnter)
	writeSnapshot(t, directory, "reader", awaitSnapshot(t, captures, "Читаемая строка 0"))
	screen.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}

func snapshotColor(color tcell.Color) string {
	if value := color.Hex(); value >= 0 {
		return fmt.Sprintf("#%06x", value)
	}
	return "default"
}

func awaitSnapshot(t *testing.T, captures <-chan screenSnapshot, contains string) screenSnapshot {
	t.Helper()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	for {
		select {
		case snapshot := <-captures:
			if strings.Contains(snapshot.Text, contains) {
				return snapshot
			}
		case <-timer.C:
			t.Fatalf("состояние снимка не получено: %s", contains)
			return screenSnapshot{}
		}
	}
}

func writeSnapshot(t *testing.T, directory, state string, snapshot screenSnapshot) {
	t.Helper()
	snapshot.State = state
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, state+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	const cellWidth, cellHeight, header = 9, 18, 30
	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d"><title>LibreShelf — tcell SimulationScreen — %s</title><rect width="100%%" height="100%%" fill="#10151d"/><text x="10" y="19" fill="#a9b8cb" font-family="monospace" font-size="12">tcell SimulationScreen · %s · %d×%d · реконструкция ячеек</text>`, snapshot.Width*cellWidth, snapshot.Height*cellHeight+header, snapshot.Width*cellWidth, snapshot.Height*cellHeight+header, state, state, snapshot.Width, snapshot.Height)
	for _, cell := range snapshot.Cells {
		background := cell.Background
		if background == "default" {
			background = "#10151d"
		}
		fmt.Fprintf(&svg, `<rect x="%d" y="%d" width="9" height="18" fill="%s"/>`, cell.X*cellWidth, cell.Y*cellHeight+header, background)
	}
	for _, cell := range snapshot.Cells {
		if strings.TrimSpace(cell.Text) == "" {
			continue
		}
		foreground := cell.Foreground
		if foreground == "default" {
			foreground = "#e2e8f0"
		}
		weight := "normal"
		if cell.Bold {
			weight = "bold"
		}
		fmt.Fprintf(&svg, `<text x="%d" y="%d" fill="%s" font-family="DejaVu Sans Mono,monospace" font-size="14" font-weight="%s">%s</text>`, cell.X*cellWidth, cell.Y*cellHeight+header+14, foreground, weight, html.EscapeString(cell.Text))
	}
	svg.WriteString("</svg>\n")
	if err := os.WriteFile(filepath.Join(directory, state+".svg"), []byte(svg.String()), 0600); err != nil {
		t.Fatal(err)
	}
}
