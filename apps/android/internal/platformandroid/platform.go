package platformandroid

import (
	"context"

	"github.com/egoist/mygo"
)

func Version(ctx context.Context) (int64, error) {
	var version int64
	err := mygo.Native("libreshelfPlatform").Call(ctx, "version", nil, &version)
	return version, err
}

type ExitEvent struct {
	Reason      string `json:"reason"`
	TimestampMS int64  `json:"timestamp_ms"`
	Foreground  *bool  `json:"foreground,omitempty"`
	RSSKiB      int64  `json:"rss_kib,omitempty"`
	Activity    string `json:"activity,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

type ExitHistoryResult struct {
	Supported bool        `json:"supported"`
	Version   string      `json:"version"`
	OSVersion string      `json:"os_version"`
	Events    []ExitEvent `json:"events"`
}

func ExitHistory(ctx context.Context) (ExitHistoryResult, error) {
	var history ExitHistoryResult
	err := mygo.Native("libreshelfPlatform").Call(ctx, "exitHistory", nil, &history)
	return history, err
}

func RecordRendererExit(ctx context.Context, detail string) error {
	return mygo.Native("libreshelfPlatform").Call(ctx, "recordRendererExit", map[string]string{"detail": detail}, nil)
}

func NoBackupPath(ctx context.Context) (string, error) {
	var path string
	err := mygo.Native("libreshelfPlatform").Call(ctx, "noBackupPath", nil, &path)
	return path, err
}

func LANPrefixes(ctx context.Context) ([]string, error) {
	var result []string
	err := mygo.Native("libreshelfPlatform").Call(ctx, "lanPrefixes", nil, &result)
	return result, err
}

func GoogleEmail(ctx context.Context) (string, error) {
	var email string
	err := mygo.Native("libreshelfPlatform").Call(ctx, "email", nil, &email)
	return email, err
}

func UseCompatibleAudio(ctx context.Context) (bool, error) {
	var compatible bool
	err := mygo.Native("libreshelfPlatform").Call(ctx, "useCompatibleAudio", nil, &compatible)
	return compatible, err
}

func InstallUpdate(ctx context.Context, path string) error {
	return mygo.Native("libreshelfPlatform").Call(ctx, "install", map[string]string{"path": path}, nil)
}

func ShareURL(ctx context.Context, address, language string) error {
	return mygo.Native("libreshelfPlatform").Call(ctx, "shareURL", map[string]string{"url": address, "ui_language": language}, nil)
}

func ShareBookFile(ctx context.Context, path, name, language string) error {
	return mygo.Native("libreshelfPlatform").Call(ctx, "shareBookFile", map[string]string{"path": path, "name": name, "ui_language": language}, nil)
}

func ShareDeviceInvitation(ctx context.Context, invitation, apk, language string) error {
	return mygo.Native("libreshelfPlatform").Call(ctx, "shareDeviceInvitation", map[string]string{"url": invitation, "apk": apk, "ui_language": language}, nil)
}

type ServerAddressEdit struct {
	Accepted  bool   `json:"accepted"`
	Submitted bool   `json:"submitted"`
	Address   string `json:"address"`
}

func EditServerAddress(ctx context.Context, id int64, title, address, hint, language string, submit bool) (ServerAddressEdit, error) {
	var result ServerAddressEdit
	err := mygo.Native("libreshelfPlatform").Call(ctx, "editServerAddress", map[string]any{
		"id": id, "title": title, "address": address, "hint": hint, "ui_language": language, "submit": submit,
	}, &result)
	return result, err
}
