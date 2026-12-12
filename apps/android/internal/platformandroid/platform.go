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

func ShareURL(ctx context.Context, address string) error {
	return mygo.Native("libreshelfPlatform").Call(ctx, "shareURL", map[string]string{"url": address}, nil)
}

func ShareDeviceInvitation(ctx context.Context, invitation, apk string) error {
	return mygo.Native("libreshelfPlatform").Call(ctx, "shareDeviceInvitation", map[string]string{"url": invitation, "apk": apk}, nil)
}
