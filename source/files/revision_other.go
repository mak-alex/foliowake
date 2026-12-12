//go:build !darwin && !linux

package files

import "io/fs"

// shortcut: на других платформах используется время изменения, расширять при включении этих платформ в выпуск.
func fileRevision(fs.FileInfo) string { return "" }
