package service

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func makePortableUpdateWorkspace(parent, prefix string) (string, func(bool), error) {
	parentPath, err := windowsUpdatePath(parent)
	if err != nil {
		return "", nil, err
	}
	volume := make([]uint16, 32768)
	if err := windows.GetVolumePathName(parentPath, &volume[0], uint32(len(volume))); err != nil {
		return "", nil, err
	}
	drive := windows.GetDriveType(&volume[0])
	if drive != windows.DRIVE_FIXED && drive != windows.DRIVE_REMOVABLE {
		return "", nil, errors.New("для обновления укажите каталог на локальном диске NTFS")
	}
	var filesystem [32]uint16
	if err := windows.GetVolumeInformation(&volume[0], nil, 0, nil, nil, nil, &filesystem[0], uint32(len(filesystem))); err != nil {
		return "", nil, err
	}
	if windows.UTF16ToString(filesystem[:]) != "NTFS" {
		return "", nil, errors.New("для обновления укажите каталог на локальном диске NTFS")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", nil, err
	}
	// Снимок содержит данные профиля даже при установке из общей папки.
	sid := user.User.Sid.String()
	descriptor, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + sid + ")")
	if err != nil {
		return "", nil, err
	}
	attributes := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: descriptor}
	path := filepath.Join(parent, prefix+rand.Text())
	full, err := windowsUpdatePath(path)
	if err != nil {
		return "", nil, err
	}
	if err := windows.CreateDirectory(full, &attributes); err != nil {
		return "", nil, err
	}
	// Дескриптор удерживает путь рабочей папки при проверке и запуске кандидата.
	handle, err := windows.CreateFile(full, windows.READ_CONTROL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		_ = os.Remove(path)
		return "", nil, err
	}
	info, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return "", nil, err
	}
	owner, _, err := info.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		_ = windows.CloseHandle(handle)
		return "", nil, errors.New("владелец рабочей папки обновления изменился")
	}
	return path, func(keep bool) {
		_ = windows.CloseHandle(handle)
		if !keep {
			_ = os.RemoveAll(path)
		}
	}, nil
}

func publishUpdateDirectory(stage, target string) error {
	from, err := windowsUpdatePath(stage)
	if err != nil {
		return err
	}
	to, err := windowsUpdatePath(target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}

func syncUpdateRecoveryPath(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	// Windows записывает файлы через FlushFileBuffers, каталоги публикуются через MoveFileEx.
	if info.IsDir() {
		return nil
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func windowsUpdatePath(path string) (*uint16, error) {
	path = strings.TrimPrefix(path, `\\?\`)
	volume := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || len(volume) != 2 || volume[1] != ':' {
		return nil, fmt.Errorf("для обновления укажите абсолютный путь на локальном диске: %s", path)
	}
	return windows.UTF16PtrFromString(`\\?\` + filepath.Clean(path))
}
