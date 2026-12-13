package pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/format/internal/content"
	"os"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/color"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// ExportAnnotation содержит области в координатах видимой физической страницы.
type ExportAnnotation struct {
	ID, Kind, Title, Text, Color string
	Page                         int
	Areas                        []book.PageRegion
}

// WriteAnnotatedCopy добавляет слой аннотаций во временную копию исходного файла.
func WriteAnnotatedCopy(ctx context.Context, sourcePath, tempDir string, marks []ExportAnnotation) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	source, err := os.Open(sourcePath)
	if err != nil {
		return "", err
	}
	defer source.Close()
	conf := model.NewDefaultConfiguration()
	conf.Cmd = model.ADDANNOTATIONS
	conf.WriteObjectStream = false
	conf.PostProcessValidate = true
	doc, err := api.ReadAndValidate(ctx, source, conf)
	if errors.Is(err, pdfcpu.ErrWrongPassword) || (err == nil && doc.Encrypt != nil) {
		return "", errors.New("экспорт аннотаций зашифрованного PDF недоступен")
	}
	if err != nil {
		return "", err
	}
	if doc.XRefTable.Version() < model.V14 {
		return "", errors.New("для экспорта аннотаций нужен PDF версии 1.4 или новее")
	}
	// Сохраняем вид таблицы ссылок, чтобы просмотрщик прочитал добавленную ревизию.
	conf.WriteXRefStream = doc.Read.UsingXRefStreams
	pages, err := doc.PageBoundaries(ctx, nil)
	if err != nil {
		return "", err
	}
	annotations := make(map[int][]model.AnnotationRenderer)
	for _, mark := range marks {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if mark.Page < 1 || mark.Page > len(pages) || len(mark.Areas) == 0 {
			return "", errors.New("область аннотации PDF недоступна")
		}
		for _, area := range mark.Areas {
			if !area.Valid() {
				return "", errors.New("область аннотации выходит за видимую страницу PDF")
			}
		}
		annotation, err := annotationWithAppearance(doc, pages[mark.Page-1], mark)
		if err != nil {
			return "", err
		}
		annotations[mark.Page] = append(annotations[mark.Page], annotation)
	}
	ok, err := pdfcpu.AddAnnotationsMap(ctx, doc, annotations, true)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("нет аннотаций для экспорта")
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	output, err := os.CreateTemp(tempDir, ".prepare-annotated-pdf-*")
	if err != nil {
		return "", err
	}
	name := output.Name()
	ready := false
	defer func() {
		output.Close()
		if !ready {
			_ = os.Remove(name)
		}
	}()
	if _, err := io.Copy(output, content.Reader{Context: ctx, Source: source}); err != nil {
		return "", err
	}
	if err := api.WriteIncr(ctx, doc, output, conf); err != nil {
		return "", err
	}
	if err := output.Close(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ready = true
	return name, nil
}

type annotationAppearance struct {
	model.AnnotationRenderer
	ref types.IndirectRef
}

func (a annotationAppearance) RenderDict(ctx context.Context, table *model.XRefTable, page *types.IndirectRef) (types.Dict, error) {
	dict, err := a.AnnotationRenderer.RenderDict(ctx, table, page)
	if err != nil {
		return nil, err
	}
	dict["AP"] = types.Dict{"N": a.ref}
	return dict, nil
}

func annotationWithAppearance(doc *model.Context, page model.PageBoundaries, mark ExportAnnotation) (model.AnnotationRenderer, error) {
	media, crop := page.MediaBox(), page.CropBox()
	if media == nil || crop == nil || page.Rot%90 != 0 {
		return nil, errors.New("размер или поворот страницы PDF недоступен")
	}
	visible := types.NewRectangle(max(media.LL.X, crop.LL.X), max(media.LL.Y, crop.LL.Y), min(media.UR.X, crop.UR.X), min(media.UR.Y, crop.UR.Y))
	if visible.Width() <= 0 || visible.Height() <= 0 {
		return nil, errors.New("у страницы PDF нет видимой области")
	}
	project := func(u, v float64) types.Point {
		switch (page.Rot%360 + 360) % 360 {
		case 90:
			u, v = v, 1-u
		case 180:
			u, v = 1-u, 1-v
		case 270:
			u, v = 1-v, u
		}
		return types.Point{X: visible.LL.X + u*visible.Width(), Y: visible.UR.Y - v*visible.Height()}
	}

	var quads types.QuadPoints
	for _, area := range mark.Areas {
		r, b := area.X+area.Width, area.Y+area.Height
		quads.AddQuadLiteral(types.QuadLiteral{
			P1: project(area.X, area.Y), P2: project(r, area.Y),
			P3: project(area.X, b), P4: project(r, b),
		})
	}
	rect := *quads[0].EnclosingRectangle(0)
	for _, q := range quads[1:] {
		box := q.EnclosingRectangle(0)
		rect.LL.X, rect.LL.Y = min(rect.LL.X, box.LL.X), min(rect.LL.Y, box.LL.Y)
		rect.UR.X, rect.UR.Y = max(rect.UR.X, box.UR.X), max(rect.UR.Y, box.UR.Y)
	}
	palette := color.SimpleColor{R: 1, G: .8}
	switch mark.Color {
	case "blue":
		palette = color.SimpleColor{R: .18, G: .52, B: 1}
	case "green":
		palette = color.SimpleColor{R: .27, G: .8, B: .56}
	case "pink":
		palette = color.SimpleColor{R: .94, G: .43, B: .73}
	}
	var renderer model.AnnotationRenderer
	var appearance strings.Builder
	resources := types.Dict{}
	switch mark.Kind {
	case "area":
		palette = color.SimpleColor{R: .1, G: .32, B: 1}
		width := min(2.5, min(rect.Width(), rect.Height())/3)
		renderer = model.NewSquareAnnotation(rect, 0, mark.Text, mark.ID, "", model.AnnPrint, &palette, "", nil, nil, "", mark.Title, nil, 0, 0, 0, 0, width, model.BSSolid, false, 0)
		fmt.Fprintf(&appearance, "q %.4f %.4f %.4f RG %.4f w %.4f %.4f %.4f %.4f re S Q", palette.R, palette.G, palette.B, width, width/2, width/2, rect.Width()-width, rect.Height()-width)
	case "highlight":
		renderer = model.NewHighlightAnnotation(rect, 0, mark.Text, mark.ID, "", model.AnnPrint, &palette, 0, 0, 0, "", nil, nil, "", mark.Title, quads)
		resources["ExtGState"] = types.Dict{"Mark": types.Dict{"Type": types.Name("ExtGState"), "BM": types.Name("Multiply"), "ca": types.Float(.65)}}
		fmt.Fprintf(&appearance, "q /Mark gs %.4f %.4f %.4f rg\n", palette.R, palette.G, palette.B)
		for _, q := range quads {
			box := q.EnclosingRectangle(0)
			fmt.Fprintf(&appearance, "%.4f %.4f %.4f %.4f re f\n", box.LL.X-rect.LL.X, box.LL.Y-rect.LL.Y, box.Width(), box.Height())
		}
		appearance.WriteString("Q")
	case "note":
		renderer = model.NewTextAnnotation(rect, 0, mark.Text, mark.ID, "", model.AnnPrint, &palette, "", nil, nil, "", mark.Title, 0, 0, 0, false, "Comment")
		fmt.Fprintf(&appearance, "q 1 .8 0 rg 0 0 %.4f %.4f re f .2 .2 .2 RG 1 w %.4f %.4f m %.4f %.4f l %.4f %.4f m %.4f %.4f l S Q",
			rect.Width(), rect.Height(),
			rect.Width()*.2, rect.Height()*.4, rect.Width()*.8, rect.Height()*.4,
			rect.Width()*.2, rect.Height()*.65, rect.Width()*.8, rect.Height()*.65)
	default:
		return nil, errors.New("неизвестный тип аннотации PDF")
	}
	form, err := doc.NewStreamDictForBuf([]byte(appearance.String()))
	if err != nil {
		return nil, err
	}
	form.InsertName("Type", "XObject")
	form.InsertName("Subtype", "Form")
	form.Insert("BBox", types.NewNumberArray(0, 0, rect.Width(), rect.Height()))
	form.Insert("Resources", resources)
	if err := form.Encode(); err != nil {
		return nil, err
	}
	ref, err := doc.IndRefForNewObject(*form)
	if err != nil {
		return nil, err
	}
	doc.Write.IncrementWithObjNr(ref.ObjectNumber.Value())
	return annotationAppearance{renderer, *ref}, nil
}
