package book

// PageText связывает слова с физической страницей в пунктах от её верхнего левого угла.
type PageText struct {
	Page    int            `json:"page"`
	Chapter int            `json:"chapter"`
	Width   float64        `json:"width"`
	Height  float64        `json:"height"`
	Words   []PageTextWord `json:"words"`
	Blocks  []string       `json:"blocks,omitempty"`
	Reason  string         `json:"reason,omitempty"`
}

// PageTextWord содержит границы слова и, при однозначном сопоставлении, смещение в рунах.
type PageTextWord struct {
	Text   string  `json:"text"`
	XMin   float64 `json:"x_min"`
	YMin   float64 `json:"y_min"`
	XMax   float64 `json:"x_max"`
	YMax   float64 `json:"y_max"`
	Block  *int    `json:"block,omitempty"`
	Offset *int    `json:"offset,omitempty"`
}
