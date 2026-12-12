package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"libreshelf/internal/releaseupdate"
	"libreshelf/service"
	"os"
	"os/signal"
	"syscall"
)

func checkUpdate(args []string) error {
	flags := flag.NewFlagSet("check-update", flag.ContinueOnError)
	directory := flags.String("download", "", "существующий каталог для сохранения проверенного архива")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "foliowake check-update — проверить стабильную версию и показать переносимый архив.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("команда check-update не принимает аргументы")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	result, err := releaseupdate.Check(ctx, service.Version)
	if err != nil {
		return err
	}
	fmt.Printf("Текущая версия Foliowake: %s\nПоследний стабильный выпуск: %s\n", service.Version, result.Version)
	if !result.Newer {
		fmt.Println("Обновлений нет.")
		return nil
	}
	if result.Notes != "" {
		fmt.Printf("\nЧто изменилось\n%s\n", result.Notes)
	}
	fmt.Printf("\nВыпуск: %s\n", result.URL)
	if result.Package == nil {
		message := "Для этой системы в выпуске нет совместимого переносимого архива."
		if *directory != "" {
			return errors.New(message)
		}
		fmt.Println(message)
		return nil
	}
	fmt.Printf("Переносимый архив: %s (%d байт)\nСкачать: %s\nSHA-256: %s\n",
		result.Package.Name, result.Package.Size, result.Package.URL, result.Package.SHA256)
	if *directory != "" {
		fmt.Fprintln(os.Stderr, "Скачиваем архив и проверяем SHA-256…")
		path, err := releaseupdate.Download(ctx, result, *directory)
		if err != nil {
			return err
		}
		fmt.Printf("Проверенный архив сохранён: %s\n", path)
	}
	return nil
}
