# Фикстуры Kindle

«Тихая гавань» создана для тестов Foliowake. Текст и растровые иллюстрации синтетические. Исходный EPUB хранится рядом с производными файлами. Для повторной генерации использовался Calibre 7.6.0.

```sh
ebook-convert source.epub synthetic.azw3
ebook-convert source.epub synthetic-hybrid.mobi --mobi-file-type both
ebook-convert source.epub synthetic-legacy.mobi --mobi-file-type old
```

Тесты используют готовые файлы и запускаются автономно.
