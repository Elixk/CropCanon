package tools

import (
	"regexp"
	"strings"
	"unicode"
)

// PageVisionObservation holds the visual reading result for a single page.
type PageVisionObservation struct {
	KnowledgeID   string   `json:"knowledge_id"`
	Title         string   `json:"title,omitempty"`
	Page          int      `json:"page"`
	PageClass     string   `json:"page_class,omitempty"`
	ImageURLs     []string `json:"image_urls,omitempty"`
	VisionSummary string   `json:"vision_summary"`
	OCRText       string   `json:"ocr_text,omitempty"`
	TextExcerpt   string   `json:"text_excerpt,omitempty"`
	ParseRisk     bool     `json:"parse_risk"`
	RiskReasons   []string `json:"risk_reasons,omitempty"`
	Source        string   `json:"source"` // "vlm_inspector" | "stored_page_images" | "page_chunks_fallback"
}

// A focused question explicitly requests pixels, even for well-formed text.
// Count real letters (including Han) rather than requiring English stop words.
func (obs *PageVisionObservation) preparePageText(pageText, question string) string {
	// Limit the displayed excerpt only. Broken text often follows a clean abstract.
	obs.TextExcerpt = truncateString(pageText, 2000)
	if strings.TrimSpace(question) != "" {
		return "explicit_question"
	}
	switch strings.ToUpper(strings.TrimSpace(obs.PageClass)) {
	case "SCAN", "TABLE", "GRAPHIC", "GARBLED":
		return "visual_class"
	}
	if obs.ParseRisk {
		return "parse_risk"
	}
	readable, damaged := 0, 0
	for _, text := range []string{pageText, obs.OCRText} {
		if fragmentedPageText(text) {
			return "garbled"
		}
		for _, r := range text {
			switch {
			case r == unicode.ReplacementChar || unicode.Is(unicode.Co, r):
				damaged++
			case unicode.IsLetter(r) || unicode.IsDigit(r):
				readable++
			}
		}
	}
	if damaged >= 3 && damaged*10 >= readable+damaged {
		return "garbled"
	}
	if readable < 30 {
		return "sparse"
	}
	return "readable_text"
}

// Broken font mappings can split body prose into plausible ASCII letters.
// Require a dense run; numbers, operators and non-Latin text break the run.
var pageLetterRun = regexp.MustCompile(`[a-zA-Z]+(?:[[:space:]]+[a-zA-Z]+){11,}`)

func fragmentedPageText(text string) bool {
	for _, run := range pageLetterRun.FindAllString(text, -1) {
		words := strings.Fields(run)
		singles, short := 0, 0
		update := func(word string, delta int) {
			if len(word) <= 2 {
				short += delta
			}
			if len(word) == 1 && word[0] >= 'a' && word[0] <= 'z' {
				singles += delta
			}
		}
		for i, word := range words {
			update(word, 1)
			if i >= 12 {
				update(words[i-12], -1)
			}
			if i >= 11 && singles >= 6 && short >= 10 {
				return true
			}
		}
	}
	return false
}

func truncateString(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "..."
}
