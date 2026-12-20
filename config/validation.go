package config

import (
	"libreshelf/book"
	"libreshelf/source"
	"strings"
)

// ValidationError preserves Russian diagnostics for existing callers and exposes the generated constraints in each interface language.
type ValidationError struct {
	messages [][3]string
}

func (e *ValidationError) Error() string { return e.Text("ru") }

func (e *ValidationError) Text(language string) string {
	index := 0
	switch language {
	case "en":
		index = 1
	case "kk":
		index = 2
	}
	messages := make([]string, len(e.messages))
	for i, entry := range e.messages {
		messages[i] = entry[index]
	}
	return strings.Join(messages, "; ")
}

// ValidationTranslations recognizes only generated validation diagnostics. Unknown wrappers retain their full raw context.
func ValidationTranslations(err error) (en, kk string, ok bool) {
	if validation, ok := err.(*ValidationError); ok {
		return validation.Text("en"), validation.Text("kk"), true
	}
	switch err {
	case book.ErrPronunciationLimit:
		return "The pronunciation dictionary allows up to 256 entries", "Айтылым сөздігінде 256 жазбаға дейін болуы мүмкін", true
	case book.ErrPronunciationRule:
		return "Enter a single Russian word and the same word with stress or the letter ё", "Бір орыс сөзін және сол сөздің екпін қойылған немесе ё әрпі бар нұсқасын көрсетіңіз", true
	case book.ErrComicSeriesAliasLimit:
		return "A source can have up to 64 series name variants", "Дереккөзде серия атауының 64 нұсқасына дейін болуы мүмкін", true
	case book.ErrComicSeriesAliasName:
		return "Enter the variant and series name, up to 128 characters each", "Нұсқа мен серия атауын көрсетіңіз, әрқайсысы 128 таңбадан аспауы тиіс", true
	case book.ErrComicSeriesAliasAmbiguous:
		return "The name variant or primary series spelling is duplicated ambiguously", "Атау нұсқасы немесе негізгі серияның жазылуы екіұшты қайталанған", true
	case book.ErrComicSeriesAliasTarget:
		return "The primary series name cannot also be a variant", "Негізгі серия атауы бір уақытта нұсқа бола алмайды", true
	case source.ErrINPXFolderCount:
		return "Invalid INPX subfolders: enter no more than 16 subfolders", "INPX ішкі бумалары жарамсыз: 16-дан артық ішкі буманы көрсетпеңіз", true
	case source.ErrINPXFolderPath:
		return "Invalid INPX subfolders: paths must be relative and use / as the separator", "INPX ішкі бумалары жарамсыз: жолдар салыстырмалы болып, / таңбасымен бөлінуі тиіс", true
	case source.ErrINPXFolderName:
		return "Invalid INPX subfolders: a subfolder name exceeds 255 bytes", "INPX ішкі бумалары жарамсыз: ішкі бума атауы 255 байттан асады", true
	case source.ErrINPXFolderDuplicate:
		return "Invalid INPX subfolders: subfolders must be unique", "INPX ішкі бумалары жарамсыз: ішкі бумалар бірегей болуы тиіс", true
	default:
		return "", "", false
	}
}
