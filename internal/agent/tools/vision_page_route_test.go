package tools

import (
	"strings"
	"testing"
)

func TestVisionRouteBeyondExcerpt(t *testing.T) {
	prefix := strings.Repeat("甘蔗产量。", 400)
	const fragments = "h i id ti Th t i dd thi d b iti ll"
	for _, tc := range []struct{ name, tail, ocr, want string }{
		{"clean Chinese", "成熟期记录", "", "readable_text"},
		{"element symbols", "N P K Ca Mg Mn Fe S Cu B Mo Zn", "", "readable_text"},
		{"damaged body", fragments, "", "garbled"},
		{"damaged OCR", "处理对照", fragments, "garbled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obs := PageVisionObservation{PageClass: "TEXT", OCRText: tc.ocr}
			if got := obs.preparePageText(prefix+tc.tail, ""); got != tc.want {
				t.Fatalf("route = %s, want %s", got, tc.want)
			}
			if obs.TextExcerpt != prefix+"..." || obs.OCRText != tc.ocr {
				t.Fatal("preview boundary or original OCR changed")
			}
		})
	}
}
