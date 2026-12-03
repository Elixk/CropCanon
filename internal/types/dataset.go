package types

const (
	DatasetFormatDefault      = "default"
	DatasetFormatSugarcaneLit = "SugarcaneLit"
	DatasetFormatAgriLit      = "AgriLit"
	DatasetFormatCropBridge   = "CropBridge"
	DatasetFormatStats        = "Stats"
)

// QAPair represents a complete QA example with question, related passages and answer.
type QAPair struct {
	QID      int      `json:"qid"`      // Question ID
	Question string   `json:"question"` // Question text
	PIDs     []int    `json:"pids"`     // Related passage IDs
	Passages []string `json:"passages"` // Passage texts
	AID      int      `json:"aid"`      // Answer ID
	Answer   string   `json:"answer"`   // Answer text

	// CropCanon Agronomy Bench fields
	CaseID          string   `json:"case_id,omitempty"`
	DatasetFormat   string   `json:"dataset_format,omitempty"`
	CropDomain      string   `json:"crop_domain,omitempty"`
	AllowedCrops    []string `json:"allowed_crops,omitempty"`
	ForbiddenCrops  []string `json:"forbidden_crops,omitempty"`
	Unanswerable    bool     `json:"unanswerable,omitempty"`
	ExpectedNumbers []string `json:"expected_numbers,omitempty"`
	ExpectedQuotes  []string `json:"expected_quotes,omitempty"`
	PassageCrops    []string `json:"passage_crops,omitempty"`
	GoldDocIDs      []string `json:"gold_doc_ids,omitempty"`
	GoldDocTitles   []string `json:"gold_doc_titles,omitempty"`
}
