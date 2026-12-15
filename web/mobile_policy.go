package web

import "slices"

const ComicContentProofHeader = "X-LibreShelf-Comic-SHA256"

// Допустимые маршруты чтения и пользовательских данных одинаковы для мобильного сервера и клиента.
var mobilePatterns = [...]string{
	"GET /api/v1/auth/profile", "POST /api/v1/auth/logout", "POST /api/v1/auth/totp/setup",
	"POST /api/v1/auth/totp/enable", "POST /api/v1/auth/totp/disable",
	"GET /api/v1/auth/devices", "POST /api/v1/auth/devices/{id}/revoke",
	"POST /api/v1/imports/books", "GET /api/v1/profile/inpx/{kind}",
	"GET /api/v1/health", "GET /api/v1/books", "GET /api/v1/authors", "GET /api/v1/series",
	"GET /api/v1/reading/continue", "GET /api/v1/discovery", "GET /api/v1/series/order",
	"GET /api/v1/facets", "GET /api/v1/stats", "GET /api/v1/sources", "GET /api/v1/jobs",
	"GET /api/v1/sources/{id}/browse", "POST /api/v1/sources/{id}/acquire",
	"GET /api/v1/text-index", "GET /api/v1/text-search",
	"GET /api/v1/settings", "GET /api/v1/settings/schema", "PUT /api/v1/settings",
	"GET /api/v1/books/{id}", "GET /api/v1/books/{id}/copies", "GET /api/v1/books/{id}/series/next",
	"PUT /api/v1/books/{id}/copies/visibility",
	"GET /api/v1/books/{id}/cover", "GET /api/v1/books/{id}/excerpt", "GET /api/v1/books/{id}/download",
	"PATCH /api/v1/books/{id}/state", "POST /api/v1/books/{id}/open", "PUT /api/v1/books/{id}/text-encoding",
	"GET /api/v1/reader/{session}/chapters/{index}", "GET /api/v1/reader/{session}/resources/{resource}",
	"GET /api/v1/reader/{session}/audio/{track}",
	"GET /api/v1/reader/{session}/pages/{page}", "GET /api/v1/reader/{session}/pages/{page}/text",
	"GET /api/v1/narration/voices", "POST /api/v1/reader/{session}/narration",
	"GET /api/v1/reader/{session}/search", "POST /api/v1/reader/{session}/locate",
	"POST /api/v1/reader/{session}/annotations/pdf", "DELETE /api/v1/reader/{session}",
	"GET /api/v1/books/{id}/ocr", "POST /api/v1/books/{id}/ocr", "DELETE /api/v1/books/{id}/ocr",
	"GET /api/v1/books/{id}/annotations", "POST /api/v1/books/{id}/annotations",
	"GET /api/v1/annotations", "GET /api/v1/annotations/export", "GET /api/v1/annotations/{id}", "PATCH /api/v1/annotations/{id}",
	"PATCH /api/v1/annotations/{id}/position", "DELETE /api/v1/annotations/{id}",
	"GET /api/v1/collections", "POST /api/v1/collections", "PATCH /api/v1/collections/{id}",
	"GET /api/v1/collections/members",
	"DELETE /api/v1/collections/{id}", "POST /api/v1/collections/{id}/books",
	"DELETE /api/v1/collections/{id}/books/{book_id}",
	"GET /api/v1/collections/{id}/study-notes", "POST /api/v1/collections/{id}/study-notes",
	"GET /api/v1/collections/{id}/study-notes/{note_id}", "PATCH /api/v1/collections/{id}/study-notes/{note_id}",
	"GET /api/v1/collections/{id}/study-notes/{note_id}/markdown",
}

// MobileAPIPatterns возвращает копию списка маршрутов мобильного интерфейса.
func MobileAPIPatterns() []string { return slices.Clone(mobilePatterns[:]) }

// AllowsMobileAPI сообщает, предназначен ли маршрут для мобильного подключения.
func AllowsMobileAPI(pattern string) bool { return slices.Contains(mobilePatterns[:], pattern) }
