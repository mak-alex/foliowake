package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"libreshelf/service"
)

const (
	desktopCrashMonitorArg = "--foliowake-crash-monitor"
	desktopCrashFilename   = ".desktop-crash.json"
	desktopCrashInputLimit = 64 << 10
	desktopCrashFileLimit  = 4 << 10
	desktopCrashFrameLimit = 16
	desktopCrashFrameBytes = 160
)

var desktopCrashFrame = regexp.MustCompile(`^(libreshelf/|libreshelf-desktop\.|main\.|github\.com/egoist/mygo[./])[A-Za-z0-9_./()*\[\]-]+$`)
var desktopCrashVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][A-Za-z0-9.+-]+)?$`)

type desktopCrash struct {
	dataDir string
}

type desktopCrashEvent struct {
	TimestampMS int64    `json:"timestamp_ms"`
	Reason      string   `json:"reason"`
	Version     string   `json:"version"`
	Frames      []string `json:"frames"`
}

type desktopCrashHistory struct {
	Supported bool                `json:"supported"`
	Platform  string              `json:"platform"`
	OS        string              `json:"os"`
	Arch      string              `json:"arch"`
	Version   string              `json:"version"`
	Events    []desktopCrashEvent `json:"events"`
}

func (d *desktopCrash) History() desktopCrashHistory {
	history := desktopCrashHistory{Supported: true, Platform: "desktop", OS: runtime.GOOS, Arch: runtime.GOARCH, Version: service.Version, Events: []desktopCrashEvent{}}
	path := filepath.Join(d.dataDir, desktopCrashFilename)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > desktopCrashFileLimit {
		return history
	}
	file, err := os.Open(path)
	if err != nil {
		return history
	}
	defer file.Close()
	var event desktopCrashEvent
	if err := json.NewDecoder(io.LimitReader(file, desktopCrashFileLimit+1)).Decode(&event); err != nil ||
		event.TimestampMS <= 0 || event.Reason != "go_fatal" ||
		len(event.Version) > 40 || !desktopCrashVersion.MatchString(event.Version) || len(event.Frames) > desktopCrashFrameLimit {
		return history
	}
	for _, frame := range event.Frames {
		if len(frame) > desktopCrashFrameBytes || !desktopCrashFrame.MatchString(frame) {
			return history
		}
	}
	history.Events = append(history.Events, event)
	return history
}

func (d *desktopCrash) Clear() error {
	err := os.Remove(filepath.Join(d.dataDir, desktopCrashFilename))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func startDesktopCrashMonitor(dataDir string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	defer writer.Close()
	child := exec.Command(executable, desktopCrashMonitorArg, dataDir)
	child.Env = []string{}
	child.Stdin = reader
	if err := child.Start(); err != nil {
		return err
	}
	go func() { _ = child.Wait() }()
	// Runtime сохраняет дубликат дескриптора до завершения процесса, в том числе при раскрутке стека паники.
	return debug.SetCrashOutput(writer, debug.CrashOptions{})
}

func captureDesktopCrash(input io.Reader, dataDir string) error {
	raw, err := io.ReadAll(io.LimitReader(input, desktopCrashInputLimit))
	if err != nil || len(raw) == 0 {
		return err
	}
	if _, err := io.Copy(io.Discard, input); err != nil {
		return err
	}
	event := desktopCrashEvent{
		TimestampMS: time.Now().UnixMilli(), Reason: "go_fatal", Version: service.Version,
		Frames: extractDesktopCrashFrames(raw),
	}
	report, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dataDir, ".desktop-crash-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(report)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dataDir, desktopCrashFilename))
}

func extractDesktopCrashFrames(raw []byte) []string {
	frames := []string{}
	inStack := false
	lines := bytes.Split(raw, []byte("\n"))
	for index, line := range lines[:len(lines)-1] {
		if bytes.HasPrefix(line, []byte("goroutine ")) && bytes.HasSuffix(line, []byte("]:")) {
			if inStack {
				break
			}
			inStack = true
		}
		if !inStack || !bytes.HasPrefix(lines[index+1], []byte("\t")) {
			continue
		}
		// Позиции исходников, аргументы и сообщение паники исключаются из отчёта.
		signature := string(line)
		open := strings.LastIndexByte(signature, '(')
		if open <= 0 || open > desktopCrashFrameBytes || !strings.HasSuffix(signature, ")") {
			continue
		}
		frame := signature[:open]
		if desktopCrashFrame.MatchString(frame) {
			frames = append(frames, frame)
			if len(frames) == desktopCrashFrameLimit {
				break
			}
		}
	}
	return frames
}
