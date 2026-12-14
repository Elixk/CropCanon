package handler

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func paperPipeTestForm(t *testing.T, name, content string, metadata map[string]string) *multipart.Form {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", name)
	require.NoError(t, err)
	_, err = part.Write([]byte(content))
	require.NoError(t, err)
	raw, err := json.Marshal(metadata)
	require.NoError(t, err)
	require.NoError(t, w.WriteField("metadata", string(raw)))
	require.NoError(t, w.WriteField("channel", "api"))
	require.NoError(t, w.Close())
	form, err := multipart.NewReader(&body, w.Boundary()).ReadForm(1 << 20)
	require.NoError(t, err)
	t.Cleanup(func() { _ = form.RemoveAll() })
	return form
}

func paperPipeTestMetadata() map[string]string {
	return map[string]string{
		"paperpipe_canonical_id": "doi_10.1234_test_abcd1234",
		"paperpipe_sha256":       strings.Repeat("a", 64), "paperpipe_topic": "sugarcane",
		"doi": "10.1234/test", "title": "甘蔗与水", "authors": `["王某","Jones, T."]`,
		"journal": "Plants", "year": "2025", "published_date": "2025-01-01",
		"language": "zh", "discovery_source": "crossref",
	}
}

func TestPaperPipeUploadPolicy(t *testing.T) {
	meta := paperPipeTestMetadata()
	form := paperPipeTestForm(t, "sensitive.PDF", "%PDF-1.7\n%%EOF", meta)
	file := form.File["file"][0]
	policy, err := paperPipeUploadPolicy(form, file, meta)
	require.NoError(t, err)
	require.NotNil(t, policy)
	require.Equal(t, "paper-aaaaaaaaaaaaaaaa.pdf", file.Filename)
	require.Equal(t, []types.ParserEngineRule{{FileTypes: []string{"pdf"}, Engine: "builtin"}}, policy.ParserEngineRules)
	for _, enabled := range []*bool{policy.SummaryEnabled, policy.EnableMultimodel, policy.ImageAttrsEnabled, policy.ImageVectorEnabled, policy.GraphEnabled} {
		require.NotNil(t, enabled)
		require.False(t, *enabled)
	}
	require.Equal(t, &types.VLMConfig{}, policy.VLMConfig)
	require.Equal(t, &types.ExtractConfig{}, policy.ExtractConfig)
	require.Equal(t, &types.QuestionGenerationConfig{}, policy.QuestionGenerationConfig)
}

func TestPaperPipeDisplayNameAndCanonicalID(t *testing.T) {
	for _, id := range []string{"doi:10.1234/abc", "sha256:" + strings.Repeat("b", 64)} {
		meta := paperPipeTestMetadata()
		meta["paperpipe_canonical_id"] = id
		for _, name := range []string{"甘蔗与水-aaaaaaaaaaaa.pdf", "甘蔗与水-aaaaaaaaaaaa"} {
			form := paperPipeTestForm(t, "paper.pdf", "%PDF-1.7", meta)
			form.Value["fileName"] = []string{name}
			file := form.File["file"][0]
			_, err := paperPipeUploadPolicy(form, file, meta)
			require.NoError(t, err)
			require.Equal(t, "甘蔗与水-aaaaaaaaaaaa.pdf", file.Filename)
		}
	}
	meta := paperPipeTestMetadata()
	for _, values := range [][]string{{"../paper.pdf"}, {"C:\\temp\\paper.pdf"}, {"secret.txt"}, {"a.pdf", "b.pdf"}, {"Bearer abc.pdf"}, {"https://private.pdf"}} {
		form := paperPipeTestForm(t, "paper.pdf", "%PDF-1.7", meta)
		form.Value["fileName"] = values
		_, err := paperPipeUploadPolicy(form, form.File["file"][0], meta)
		require.Error(t, err, values)
	}
}

func TestPaperPipeReservedMetadata(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"paperpipe_canonical_id", ""}, {"paperpipe_sha256", "bad"}, {"paperpipe_topic", "../other"},
		{"paperpipe_canonical_id", "doi:10.1234/../../secret"}, {"paperpipe_canonical_id", "https://private"},
		{"paperpipe_canonical_id", "sha256:bad"}, {"paperpipe_canonical_id", "C:\\temp\\private"},
		{"paperpipe_extra", "foo"}, {"parse_risk", "low"}, {"datasource_id", "x"}, {"tag_ids", "x"},
		{"authors", "null"}, {"authors", "[1]"}, {"authors", "[null]"}, {"authors", `["https:\/\/private"]`},
		{"title", "https://private/?token=x"}, {"journal", "token=abc"}, {"language", "zh\n"},
	} {
		t.Run(tc.key+"_"+tc.value, func(t *testing.T) {
			meta := paperPipeTestMetadata()
			meta[tc.key] = tc.value
			form := paperPipeTestForm(t, "paper.pdf", "%PDF-1.7", meta)
			_, err := paperPipeUploadPolicy(form, form.File["file"][0], meta)
			require.Error(t, err)
		})
	}
	meta := map[string]string{"paperpipe_unknown": "x"}
	form := paperPipeTestForm(t, "paper.pdf", "%PDF-1.7", meta)
	_, err := paperPipeUploadPolicy(form, form.File["file"][0], meta)
	require.Error(t, err)
}

func TestPaperPipeRejectsControlsAndNonPDF(t *testing.T) {
	meta := paperPipeTestMetadata()
	for _, key := range []string{"process_config", "tag_ids", "enable_multimodel", "fileName", "channel", "metadata"} {
		form := paperPipeTestForm(t, "paper.pdf", "%PDF-1.7", meta)
		form.Value[key] = append(form.Value[key], "")
		_, err := paperPipeUploadPolicy(form, form.File["file"][0], meta)
		require.Error(t, err, key)
	}
	for _, form := range []*multipart.Form{
		paperPipeTestForm(t, "paper.pdf", "<html>", meta),
		paperPipeTestForm(t, "paper.md", "%PDF-1.7", meta),
	} {
		_, err := paperPipeUploadPolicy(form, form.File["file"][0], meta)
		require.Error(t, err)
	}
	form := paperPipeTestForm(t, "paper.pdf", "%PDF-1.7", meta)
	form.Value["metadata"][0] = `{"title":"duplicate",` + form.Value["metadata"][0][1:]
	_, err := paperPipeUploadPolicy(form, form.File["file"][0], meta)
	require.Error(t, err)
}

func TestPaperPipeOrdinaryUploadUnchanged(t *testing.T) {
	meta := map[string]string{"title": "notes", "custom": "field"}
	form := paperPipeTestForm(t, "notes.txt", "plain", meta)
	form.Value["process_config"] = []string{"{}"}
	file := form.File["file"][0]
	policy, err := paperPipeUploadPolicy(form, file, meta)
	require.NoError(t, err)
	require.Nil(t, policy)
	require.Equal(t, "notes.txt", file.Filename)
}
