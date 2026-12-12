package service

import "golang.org/x/sys/unix"

func publishBackupProfile(stage, target string) error {
	return unix.RenamexNp(stage, target, unix.RENAME_EXCL)
}

func exchangeBackupProfile(stage, target string) error {
	return unix.RenamexNp(stage, target, unix.RENAME_SWAP)
}
