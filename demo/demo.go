// Package demo создаёт самостоятельную коллекцию оригинальных демонстрационных текстов.
package demo

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"libreshelf/source"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type sample struct{ title, author, language, genre, format, description string }

var samples = []sample{
	{"Карта затерянных земель", "Мира Север", "ru", "sf_fantasy", "fb2", "Три путешественника достигают перевала, где старые карты перестают совпадать с местностью. Оригинальная демонстрационная история LibreShelf."},
	{"Архитектура тишины", "Алексей Ветров", "ru", "comp_programming", "epub", "Наблюдения о простых контрактах, ограниченной конкуренции и ясных системах. Оригинальный учебный текст."},
	{"Сады далёкой станции", "Ирина Лесная", "ru", "sf_space", "fb2", "На орбитальной станции пытаются сохранить последний земной сад. Оригинальная демонстрационная повесть."},
	{"The Geometry of Quiet", "Alex Rowan", "en", "science", "pdf", "Original illustrated field notes about observation, geometry and patient experiments."},
	{"Город между страницами", "Мира Север", "ru", "sf_fantasy", "epub", "Библиотека, в которой соседние полки ведут в разные города. Оригинальная история для проверки EPUB."},
	{"Практика ясного кода", "Алексей Ветров", "ru", "comp_programming", "txt", "Небольшие заметки о проектировании программ и проверке предположений."},
	{"Океан подо льдом", "Ника Волна", "ru", "sf_space", "epub", "Экспедиция слушает океан, спрятанный под ледяной корой далёкой луны."},
	{"A Lantern in the Archive", "Alex Rowan", "en", "sf_fantasy", "epub", "An original short journey through a library that remembers its readers."},
	{"Звёздный атлас", "Ирина Лесная", "ru", "science", "fb2", "Истории наблюдателей, которые учатся различать следы света на ночном небе."},
	{"Осенние маршруты", "Ника Волна", "ru", "prose_contemporary", "txt", "Прогулки, разговоры и тихие открытия в городе после дождя."},
	{"Алгоритмы внимания", "Алексей Ветров", "ru", "comp_programming", "fb2", "Оригинальные заметки о планировщиках, очередях и границах ответственности."},
	{"Северный ветер", "Мира Север", "ru", "adventure", "epub", "Путь к морю по дороге, которой больше нет на картах."},
	{"Small Systems, Clear Ideas", "Alex Rowan", "en", "comp_programming", "pdf", "Original notes on queues, bounded work and observable system behaviour."},
	{"Тёплый свет маяка", "Ника Волна", "ru", "prose_contemporary", "fb2", "Хранитель маяка получает письма из городов, которые никогда не видел."},
	{"Field Notes at Dawn", "Alex Rowan", "en", "science", "txt", "Original notes about careful observation and the limits of measurement."},
	{"Словарь невозможного", "Ирина Лесная", "ru", "sf_fantasy", "fb2", "Исследователь собирает слова, которыми называют пока ещё не открытые явления."},
}

// Generate записывает несколько форматов, ZIP и INPX с различающимися признаками наличия.
func Generate(ctx context.Context, root string) ([]source.Definition, error) {
	books := filepath.Join(root, "books")
	indexed := filepath.Join(root, "indexed")
	if err := os.MkdirAll(books, 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(indexed, 0700); err != nil {
		return nil, err
	}
	for i, s := range samples {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path := filepath.Join(books, s.title+"."+s.format)
		var data []byte
		var err error
		switch s.format {
		case "fb2":
			data = makeFB2(s, i)
		case "epub":
			data, err = makeEPUB(s, i)
		case "pdf":
			data = makePDF(s)
		case "txt":
			data = []byte(s.title + "\n" + s.author + "\n\n" + chapterText(s, 0) + "\n\n" + chapterText(s, 1) + "\n\n" + chapterText(s, 2))
		}
		if err != nil {
			return nil, err
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			return nil, err
		}
	}
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	for i, s := range []sample{{"Письма из будущего", "Ирина Лесная", "ru", "sf_social", "fb2", "Демонстрация чтения FB2 непосредственно из ZIP."}, {"The Last Observatory", "Alex Rowan", "en", "sf_space", "txt", "An original short text stored inside a ZIP archive."}} {
		f, err := z.Create("shelf/" + s.title + "." + s.format)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			_, err = f.Write(makeFB2(s, 18))
		} else {
			_, err = f.Write([]byte(s.title + "\n\n" + chapterText(s, 0)))
		}
		if err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(books, "Архив-писем.zip"), archive.Bytes(), 0600); err != nil {
		return nil, err
	}
	archive.Reset()
	z = zip.NewWriter(&archive)
	f, err := z.Create("1001.fb2")
	if err != nil {
		return nil, err
	}
	s := sample{"Книга за закрытой дверью", "Мира Север", "ru", "sf_fantasy", "fb2", "Эта книга помечена удалённой в INPX, но физически присутствует в ZIP. Оригинал не удаляется."}
	data := makeFB2(s, 20)
	_, _ = f.Write(data)
	if err = z.Close(); err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(indexed, "demo-books.zip"), archive.Bytes(), 0600); err != nil {
		return nil, err
	}
	var inpx bytes.Buffer
	z = zip.NewWriter(&inpx)
	f, _ = z.Create("structure.info")
	_, _ = f.Write([]byte("AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;LIBRATE;KEYWORDS;\n"))
	f, _ = z.Create("collection.info")
	_, _ = f.Write([]byte("LibreShelf demo\nlibreshelf-demo\n65536\nОригинальные демонстрационные данные\n"))
	f, _ = z.Create("demo-books.inp")
	for _, row := range [][]string{{"Север,Мира,:", "sf_fantasy:", s.title, "", "0", "1001", strconv.Itoa(len(data)), "1001", "1", "fb2", "2026-12-10", "ru", "0", ""}, {"Север,Мира,:", "sf_fantasy:", "Утраченное письмо", "", "0", "1002", "0", "1002", "0", "fb2", "2026-12-10", "ru", "0", ""}} {
		_, _ = f.Write([]byte(strings.Join(row, "\x04") + "\x04\n"))
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	inpxPath := filepath.Join(indexed, "demo.inpx")
	if err = os.WriteFile(inpxPath, inpx.Bytes(), 0600); err != nil {
		return nil, err
	}
	return []source.Definition{{ID: "demo-library", Kind: "files", Name: "Моя первая полка", Path: books, Enabled: true, Recursive: true}, {ID: "demo-inpx", Kind: "inpx", Name: "Пример INPX и ZIP", Path: inpxPath, Enabled: true, IncludeDeleted: true}}, nil
}

func escape(value string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}

func chapterText(s sample, n int) string {
	if s.language == "en" {
		return []string{
			"The first page was waiting in the morning light. We opened the notebook and wrote down what we could actually observe. A useful map begins with a clear boundary: what is known, what is changing, and what still needs a careful experiment.\n\nBeyond the window the station turned slowly toward the sun. Every object had a place, every measurement had a reason. There was enough time to read one paragraph twice and notice something new.",
			"A small system can still contain difficult questions. We separated the work into independent parts and made the connections visible. A reader should not have to wait for the whole archive when only one page is needed.\n\nThe team kept a record of each observation. When a result changed, the earlier note remained beside it. History made the next decision easier to explain.",
			"At dusk we returned to the first question. The answer was more precise, though it was not yet complete. We marked the page and closed the notebook, knowing that the next session would begin at exactly this place.\n\nThis is an original demonstration text created for LibreShelf. It can be used to test search, notes, bookmarks and reading progress.",
		}[n%3]
	}
	return []string{
		"Утром перевал встретил их резким, прозрачным ветром. Снег лежал тонкими пластами, обнажая тёмный камень. Казалось, сама гора помнила тех, кто проходил этим путём задолго до них.\n\nАрион остановился у края тропы и долго смотрел в долину. В туманной дымке мерцали огни — скорее разбросанные костры, чем город. Лира раскрыла карту: знакомые линии расходились там, где начиналась новая дорога.\n\nОни решили сначала записать всё, что видели. Хорошая карта хранит наблюдения, а неизвестное оставляет неизвестным. В этом было больше уважения к путешествию, чем в уверенных догадках.",
		"К полудню тропа разделилась на три пути. Первый вёл к безопасной долине, второй — к свету за хребтом, третий исчезал среди камней. Каждый обещал что-то своё, и выбрать предстояло только один.\n\nЛира поправила плащ и улыбнулась. Она знала, что название перевала возникло не случайно: три ветра, три пути и три разных ответа на один вопрос. Они достали тетради и сравнили заметки, не торопясь превращать предположение в факт.\n\nКогда ветер стих, стало слышно ручей. Иногда направление подсказывает самая тихая деталь. Они отметили место на карте и продолжили путь.",
		"К вечеру перед ними открылась библиотека старого города. На каждой полке было достаточно места для новой истории. Рядом с редкими томами стояли простые тетради путешественников: никто не считал их менее важными.\n\nАрион оставил закладку на странице с рисунком перевала. Завтра они вернутся к этому месту, и всё записанное останется рядом: наблюдения, вопросы и слова, которые пока не нашли ответа.\n\nЭто оригинальный демонстрационный текст LibreShelf. Он предназначен для проверки чтения, поиска, заметок, закладок и восстановления позиции.",
	}[n%3]
}

func makeFB2(s sample, index int) []byte {
	var body strings.Builder
	for n, title := range []string{"Начало пути", "Три направления", "Возвращение"} {
		fmt.Fprintf(&body, `<section id="chapter-%d"><title><p>%s</p></title>`, n, escape(title))
		for _, p := range strings.Split(chapterText(s, n), "\n\n") {
			fmt.Fprintf(&body, "<p>%s</p>", escape(p))
		}
		body.WriteString("</section>")
	}
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink"><description><title-info><genre>%s</genre><author><first-name>%s</first-name></author><book-title>%s</book-title><annotation><p>%s</p></annotation><coverpage><image l:href="#cover"/></coverpage><lang>%s</lang></title-info><document-info><author><nickname>LibreShelf Studio</nickname></author><program-used>LibreShelf demo</program-used><date>2026-12-10</date><id>demo-%d</id><version>1.0</version></document-info></description><body>%s</body><binary id="cover" content-type="image/png">%s</binary></FictionBook>`, escape(s.genre), escape(s.author), escape(s.title), escape(s.description), s.language, index, body.String(), base64.StdEncoding.EncodeToString(cover(index))))
}

func makeEPUB(s sample, index int) ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	header := &zip.FileHeader{Name: "mimetype", Method: zip.Store}
	f, err := z.CreateHeader(header)
	if err != nil {
		return nil, err
	}
	_, _ = f.Write([]byte("application/epub+zip"))
	files := map[string][]byte{"META-INF/container.xml": []byte(`<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`), "OPS/cover.png": cover(index)}
	var manifest, spine, nav strings.Builder
	manifest.WriteString(`<item id="cover" href="cover.png" media-type="image/png" properties="cover-image"/><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>`)
	for n := range 3 {
		title := []string{"Начало пути", "Три направления", "Возвращение"}[n]
		if s.language == "en" {
			title = []string{"First light", "Three directions", "Returning"}[n]
		}
		filename := fmt.Sprintf("chapter%d.xhtml", n)
		var body strings.Builder
		fmt.Fprintf(&body, "<h1>%s</h1>", escape(title))
		if n == 0 {
			body.WriteString(`<img src="cover.png" alt="Обложка"/>`)
		}
		for _, p := range strings.Split(chapterText(s, n), "\n\n") {
			fmt.Fprintf(&body, "<p>%s</p>", escape(p))
		}
		files["OPS/"+filename] = []byte(fmt.Sprintf(`<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title>%s</title></head><body>%s</body></html>`, escape(title), body.String()))
		fmt.Fprintf(&manifest, `<item id="c%d" href="%s" media-type="application/xhtml+xml"/>`, n, filename)
		fmt.Fprintf(&spine, `<itemref idref="c%d"/>`, n)
		fmt.Fprintf(&nav, `<li><a href="%s">%s</a></li>`, filename, escape(title))
	}
	files["OPS/content.opf"] = []byte(fmt.Sprintf(`<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="id">demo-%d</dc:identifier><dc:title>%s</dc:title><dc:creator>%s</dc:creator><dc:language>%s</dc:language><dc:subject>%s</dc:subject><dc:description>%s</dc:description><meta name="cover" content="cover"/></metadata><manifest>%s</manifest><spine>%s</spine></package>`, index, escape(s.title), escape(s.author), s.language, escape(s.genre), escape(s.description), manifest.String(), spine.String()))
	files["OPS/nav.xhtml"] = []byte(fmt.Sprintf(`<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>Contents</title></head><body><nav epub:type="toc"><ol>%s</ol></nav></body></html>`, nav.String()))
	for name, data := range files {
		f, err := z.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err = f.Write(data); err != nil {
			return nil, err
		}
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func cover(seed int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 300, 450))
	palettes := [][3]float64{{22, 56, 83}, {65, 35, 69}, {28, 66, 57}, {82, 48, 25}, {35, 42, 77}, {69, 52, 76}}
	p := palettes[seed%len(palettes)]
	for y := range 450 {
		for x := range 300 {
			f := 0.55 + 0.65*float64(y)/450
			glow := math.Max(0, 1-math.Hypot(float64(x-220), float64(y-150))/190)
			r := math.Min(255, p[0]*f+130*glow)
			g := math.Min(255, p[1]*f+100*glow)
			b := math.Min(255, p[2]*f+60*glow)
			if y > 280+int(35*math.Sin(float64(x)/75+float64(seed))) {
				r *= .5
				g *= .55
				b *= .6
			}
			if y > 360+int(20*math.Sin(float64(x)/35)) {
				r *= .55
				g *= .55
				b *= .6
			}
			if ((x*7919+y*3571+seed*13)%11003) < 7 && y < 280 {
				r = 230
				g = 225
				b = 205
			}
			img.SetRGBA(x, y, color.RGBA{uint8(r), uint8(g), uint8(b), 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func pdfString(s string) string {
	return strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)").Replace(s)
}

func makePDF(s sample) []byte {
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 4 0 R >>", "", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 6 0 R >>", "", "<< /Type /Font /Subtype /Type1 /BaseFont /Times-Roman >>", fmt.Sprintf("<< /Title (%s) /Author (%s) /Creator (LibreShelf demo) >>", pdfString(s.title), pdfString(s.author))}
	for page := range 2 {
		var body strings.Builder
		body.WriteString("0.09 0.15 0.23 rg 0 640 612 152 re f\n0.9 0.94 1 rg BT /F1 25 Tf 48 708 Td (")
		body.WriteString(pdfString(s.title))
		body.WriteString(") Tj ET\n0.1 0.15 0.2 rg BT /F1 12 Tf 48 610 Td 18 TL\n")
		text := chapterText(s, page)
		for _, paragraph := range strings.Split(text, "\n\n") {
			words := strings.Fields(paragraph)
			line := ""
			for _, word := range words {
				if len(line)+len(word) > 85 {
					fmt.Fprintf(&body, "(%s) Tj T*\n", pdfString(line))
					line = ""
				}
				if line != "" {
					line += " "
				}
				line += word
			}
			fmt.Fprintf(&body, "(%s) Tj T* T*\n", pdfString(line))
		}
		body.WriteString("ET\n0.3 0.55 0.75 RG 1 w 48 170 m 564 170 l S\n")
		fmt.Fprintf(&body, "BT /F1 10 Tf 48 145 Td (LibreShelf original demonstration - page %d of 2) Tj ET\n", page+1)
		stream := body.String()
		objects[3+page*2] = fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream)
	}
	var output bytes.Buffer
	output.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, object := range objects {
		offsets = append(offsets, output.Len())
		fmt.Fprintf(&output, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := output.Len()
	fmt.Fprintf(&output, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&output, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&output, "trailer\n<< /Size %d /Root 1 0 R /Info 8 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return output.Bytes()
}
