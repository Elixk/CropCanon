package handler

import (
	"encoding/json"
	"io"
	"mime/multipart"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

var (
	paperPipeID          = regexp.MustCompile("(?i)^(?:[a-z0-9_-][a-z0-9._-]{0,127}|doi:10[.][0-9]{4,9}/[a-z0-9_();.-]{1,240}|sha256:[a-f0-9]{64})$")
	paperPipeDisplayName = regexp.MustCompile("^[\\p{L}\\p{N}_ -]+$")
	paperPipeTopic       = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")
	paperPipeDigest      = regexp.MustCompile("^[0-9a-f]{64}$")
	paperPipeSensitive   = regexp.MustCompile("(?i)://|www\\.|(?:^|[?&;\\s])(?:token|access_token|api[_-]?key|signature|x-amz-signature|password|cookie|authorization)\\s*[:=]|bearer\\s+")
)

// A reserved key selects a stricter upload contract; it confers no privileges.
// The ordinary file endpoint keeps its own metadata and processing semantics.
func paperPipeUploadPolicy(form *multipart.Form, file *multipart.FileHeader, metadata map[string]string) (*types.KnowledgeProcessOverrides, error) {
	reserved := false
	for key := range metadata {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(key)), "paperpipe_") {
			reserved = true
			break
		}
	}
	if !reserved {
		return nil, nil
	}
	if len(form.File) != 1 || len(form.File["file"]) != 1 || len(form.Value["metadata"]) != 1 {
		return nil, errors.NewBadRequestError("Expected one PaperPipe file and metadata object")
	}
	var displayName string
	for key, values := range form.Value {
		switch {
		case key == "metadata", key == "channel" && len(values) == 1 && values[0] == "api":
		case key == "fileName" && len(values) == 1:
			// Sender caps the UTF-8 title at 180 bytes and appends "-" plus 12 hex digits.
			stem := values[0]
			if ext := filepath.Ext(stem); strings.EqualFold(ext, ".pdf") {
				stem = strings.TrimSuffix(stem, ext)
			}
			if len(stem) > 193 || !paperPipeDisplayName.MatchString(stem) || !validPaperPipeText(stem) {
				return nil, errors.NewBadRequestError("Invalid PaperPipe display name")
			}
			displayName = stem + ".pdf"
		default:
			return nil, errors.NewBadRequestError("Unsupported PaperPipe form field")
		}
	}
	if !validPaperPipeMetadata(form.Value["metadata"][0], metadata) {
		return nil, errors.NewBadRequestError("Invalid PaperPipe metadata")
	}
	if !strings.EqualFold(filepath.Ext(file.Filename), ".pdf") || !hasPaperPipePDFHeader(file) {
		return nil, errors.NewBadRequestError("PaperPipe requires a PDF file")
	}
	// Discard caller-provided paths and names before storage and service logging.
	if displayName == "" {
		displayName = "paper-" + metadata["paperpipe_sha256"][:16] + ".pdf"
	}
	file.Filename = displayName
	return &types.KnowledgeProcessOverrides{
		ParserEngineRules:        []types.ParserEngineRule{{FileTypes: []string{"pdf"}, Engine: "builtin"}},
		SummaryEnabled:           new(bool),
		EnableMultimodel:         new(bool),
		VLMConfig:                &types.VLMConfig{},
		ImageAttrsEnabled:        new(bool),
		ImageVectorEnabled:       new(bool),
		QuestionGenerationConfig: &types.QuestionGenerationConfig{},
		GraphEnabled:             new(bool),
		ExtractConfig:            &types.ExtractConfig{},
	}, nil
}

func hasPaperPipePDFHeader(file *multipart.FileHeader) bool {
	f, err := file.Open()
	if err != nil {
		return false
	}
	defer f.Close()
	var header [5]byte
	_, err = io.ReadFull(f, header[:])
	return err == nil && string(header[:]) == "%PDF-"
}

func validPaperPipeText(value string) bool {
	return strings.TrimSpace(value) != "" && strings.IndexFunc(value, unicode.IsControl) < 0 && !paperPipeSensitive.MatchString(value)
}

func validPaperPipeMetadata(raw string, metadata map[string]string) bool {
	id := metadata["paperpipe_canonical_id"]
	if !utf8.ValidString(raw) || !paperPipeID.MatchString(id) || strings.HasSuffix(id, "/.") || strings.HasSuffix(id, "/..") ||
		!paperPipeTopic.MatchString(metadata["paperpipe_topic"]) || !paperPipeDigest.MatchString(metadata["paperpipe_sha256"]) {
		return false
	}
	// json.Unmarshal into map[string]string accepts null and collapses repeated
	// keys. Require exactly one string token per key in the original object.
	decoder := json.NewDecoder(strings.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	count := 0
	for decoder.More() {
		if _, err := decoder.Token(); err != nil {
			return false
		}
		token, err := decoder.Token()
		if _, ok := token.(string); err != nil || !ok {
			return false
		}
		count++
	}
	if count != len(metadata) {
		return false
	}
	for key, value := range metadata {
		switch key {
		case "paperpipe_canonical_id", "paperpipe_sha256", "paperpipe_topic":
		case "doi", "title", "journal", "year", "published_date", "language", "discovery_source":
			if !validPaperPipeText(value) {
				return false
			}
		case "authors":
			var authors []string
			if json.Unmarshal([]byte(value), &authors) != nil || authors == nil {
				return false
			}
			for _, author := range authors {
				if !validPaperPipeText(author) {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}
