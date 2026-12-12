# Фикстуры Kindle

«Тихая гавань» создана для тестов Foliowake. Текст и растровые иллюстрации синтетические. Исходный EPUB хранится рядом с производными файлами. Для повторной генерации использовался Calibre 7.6.0.

```sh
ebook-convert source.epub synthetic.azw3
ebook-convert source.epub synthetic-hybrid.mobi --mobi-file-type both
ebook-convert source.epub synthetic-legacy.mobi --mobi-file-type old
```

`alternate-writer.azw3` создан из того же EPUB библиотекой [go-azw3 v0.1.2](https://pkg.go.dev/github.com/robinhoo1973/go-azw3@v0.1.2) с `DocType: "EBOK"`. Этот вариант использует абсолютные позиции в оглавлении и другой способ записи координат скелета.

Тесты используют готовые файлы и запускаются автономно.
