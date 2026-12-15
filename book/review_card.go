package book

import "strings"

// ReviewCard хранит вопрос, ответ и срок следующего повтора для заметки.
type ReviewCard struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
	DueAt    int64  `json:"due_at"`
	Step     int    `json:"step"`
}

func (c *ReviewCard) Valid() bool {
	return c == nil || (len(c.Question) <= 8192 && len(c.Answer) <= 32768 &&
		strings.TrimSpace(c.Question) != "" && strings.TrimSpace(c.Answer) != "" &&
		!strings.ContainsRune(c.Question, 0) && !strings.ContainsRune(c.Answer, 0) &&
		c.DueAt >= 0 && c.DueAt <= 253402300799999 && c.Step >= 0 && c.Step <= 5)
}
