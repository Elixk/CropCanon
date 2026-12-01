package docparser

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
)

// ErrGrobidUnavailable indicates the external GROBID HTTP service could not be
// reached or returned a non-success response.
var ErrGrobidUnavailable = errors.New("ERR_GROBID_UNAVAILABLE")

const (
	defaultGrobidTimeout           = 120 * time.Second
	defaultGrobidConsolidateHeader = "1"
	defaultGrobidPageWidthPt       = 595.0
	defaultGrobidPageHeightPt      = 842.0
)

// GrobidSectionNode represents one structural section extracted from GROBID TEI XML.
type GrobidSectionNode struct {
	Number      string `json:"number,omitempty"`
	Title       string `json:"title"`
	Level       int    `json:"level"`
	SectionType string `json:"section_type"` // abstract | body | references | back
	Start       int    `json:"start"`
	End         int    `json:"end"`
}

// GrobidReference holds one separated bibliographic citation from <listBibl>.
type GrobidReference struct {
	ID      string   `json:"id,omitempty"`
	Title   string   `json:"title,omitempty"`
	Authors []string `json:"authors,omitempty"`
	Year    string   `json:"year,omitempty"`
	DOI     string   `json:"doi,omitempty"`
	RawText string   `json:"raw_text,omitempty"`
}

// GrobidParsedDocument is the structured result of converting GROBID TEI XML.
type GrobidParsedDocument struct {
	Title        string
	Authors      []string
	DOI          string
	PMID         string
	PubDate      string
	Abstract     string
	BodyMarkdown string
	SectionTree  []GrobidSectionNode
	References   []GrobidReference
	SourceBlocks []types.SourceBlock
}

// GrobidReader calls an external GROBID HTTP service (/api/processFulltextDocument)
// to parse born-digital scholarly PDFs into TEI XML, then extracts structured
// Markdown, section tree metadata, and cleanly separated References.
type GrobidReader struct {
	endpoint          string
	timeout           time.Duration
	consolidateHeader string
	teiCoordinates    bool
	includeReferences bool
	fallbackPolicy    string // "error" (default) | "fallback"
	fallbackReader    interfaces.DocReader
	httpClient        *http.Client
}

// NewGrobidReader constructs a GROBID HTTP reader from engine overrides and an
// optional fallback reader (used only when grobid_fallback_policy="fallback").
func NewGrobidReader(overrides map[string]string, fallback interfaces.DocReader) *GrobidReader {
	endpoint := strings.TrimRight(resolveGrobidEndpoint(overrides), "/")
	timeout := requestTimeoutFromEnv("CROPCANON_GROBID_TIMEOUT",
		requestTimeoutFromEnv("WEKNORA_GROBID_TIMEOUT", defaultGrobidTimeout))
	if rawTimeout := strings.TrimSpace(overrides["grobid_timeout"]); rawTimeout != "" {
		if d, err := time.ParseDuration(rawTimeout); err == nil && d > 0 {
			timeout = d
		}
	}
	policy := strings.ToLower(strings.TrimSpace(overrides["grobid_fallback_policy"]))
	if policy == "" {
		policy = "error"
	}
	return &GrobidReader{
		endpoint:          endpoint,
		timeout:           timeout,
		consolidateHeader: stringOr(overrides["grobid_consolidate_header"], defaultGrobidConsolidateHeader),
		teiCoordinates:    parseBoolOr(overrides["grobid_tei_coordinates"], true),
		includeReferences: parseBoolOr(overrides["grobid_include_references"], false),
		fallbackPolicy:    policy,
		fallbackReader:    fallback,
	}
}

func resolveGrobidEndpoint(overrides map[string]string) string {
	if overrides != nil {
		if ep := strings.TrimSpace(overrides["grobid_endpoint"]); ep != "" {
			return ep
		}
	}
	return firstNonEmpty(
		strings.TrimSpace(os.Getenv("CROPCANON_GROBID_ENDPOINT")),
		strings.TrimSpace(os.Getenv("GROBID_ENDPOINT")),
		strings.TrimSpace(os.Getenv("CROPCANON_GROBID_URL")),
	)
}

func validateGrobidOutboundURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	if err := utils.ValidateURLForSSRF(rawURL); err != nil {
		return fmt.Errorf("GROBID URL blocked by SSRF check: %w", err)
	}
	return nil
}

func (g *GrobidReader) client() *http.Client {
	if g.httpClient != nil {
		return g.httpClient
	}
	return utils.NewSSRFSafeHTTPClient(utils.SSRFSafeHTTPClientConfig{
		Timeout:      g.timeout,
		MaxRedirects: 5,
	})
}

// PingGrobid checks whether an external GROBID service responds on /api/isalive.
func PingGrobid(endpoint string) (bool, string) {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if endpoint == "" {
		return false, "GROBID service not configured"
	}
	if err := validateGrobidOutboundURL(endpoint); err != nil {
		return false, err.Error()
	}
	client := utils.NewSSRFSafeHTTPClient(utils.SSRFSafeHTTPClientConfig{
		Timeout:      5 * time.Second,
		MaxRedirects: 3,
	})
	resp, err := client.Get(endpoint + "/api/isalive")
	if err != nil {
		return false, fmt.Sprintf("GROBID service unreachable: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode != http.StatusOK || !strings.Contains(strings.ToLower(string(body)), "true") {
		return false, fmt.Sprintf("GROBID health check failed: HTTP %d", resp.StatusCode)
	}
	return true, ""
}

// Read submits a PDF to GROBID /api/processFulltextDocument and converts the
// returned TEI XML to structured Markdown with separated References metadata.
func (g *GrobidReader) Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	if req == nil || len(req.FileContent) == 0 {
		return &types.ReadResult{Error: "no file content provided for GROBID"}, nil
	}
	if g.endpoint == "" {
		return g.handleUnavailable(ctx, req, fmt.Errorf("%w: GROBID endpoint is not configured", ErrGrobidUnavailable))
	}
	if err := validateGrobidOutboundURL(g.endpoint); err != nil {
		return &types.ReadResult{Error: err.Error()}, nil
	}

	teiBytes, err := g.processFulltextDocument(ctx, req.FileContent, req.FileName)
	if err != nil {
		return g.handleUnavailable(ctx, req, err)
	}

	parsed, err := ParseGrobidTEI(teiBytes, g.includeReferences)
	if err != nil {
		return g.handleUnavailable(ctx, req, fmt.Errorf("%w: parse TEI XML: %v", ErrGrobidUnavailable, err))
	}

	sectionTreeJSON, _ := json.Marshal(parsed.SectionTree)
	refsJSON, _ := json.Marshal(parsed.References)
	sectionStatsJSON, _ := json.Marshal(map[string]int{
		"body_sections": len(parsed.SectionTree),
		"references":    len(parsed.References),
	})

	meta := map[string]string{
		"parse_engine":         GrobidEngineName,
		"parse_risk":           "false",
		"parse_quality_score":  "1.0000",
		"risk_reasons":         "[]",
		"references_separated": "true",
		"references_count":     strconv.Itoa(len(parsed.References)),
		"section_tree":         string(sectionTreeJSON),
		"section_stats":        string(sectionStatsJSON),
		"references_json":      string(refsJSON),
	}
	if parsed.Title != "" {
		meta["title"] = parsed.Title
	}
	if parsed.DOI != "" {
		meta["doi"] = parsed.DOI
	}
	if parsed.PMID != "" {
		meta["pmid"] = parsed.PMID
	}
	if parsed.PubDate != "" {
		meta["pub_date"] = parsed.PubDate
	}
	if len(parsed.Authors) > 0 {
		if b, err := json.Marshal(parsed.Authors); err == nil {
			meta["authors"] = string(b)
		}
	}

	logger.Infof(ctx, "[GROBID] Parsed file=%s sections=%d references=%d markdown=%d chars",
		req.FileName, len(parsed.SectionTree), len(parsed.References), len(parsed.BodyMarkdown))

	return &types.ReadResult{
		MarkdownContent: parsed.BodyMarkdown,
		Metadata:        meta,
		SourceBlocks:    parsed.SourceBlocks,
	}, nil
}

func (g *GrobidReader) handleUnavailable(
	ctx context.Context,
	req *types.ReadRequest,
	cause error,
) (*types.ReadResult, error) {
	if g.fallbackPolicy == "fallback" && g.fallbackReader != nil {
		logger.Warnf(ctx, "[GROBID] Service unavailable (%v); falling back to secondary reader", cause)
		fallbackReq := *req
		fallbackReq.ParserEngine = BuiltinEngineName
		res, err := g.fallbackReader.Read(ctx, &fallbackReq)
		if err != nil {
			return nil, fmt.Errorf("GROBID failed (%v) and fallback failed: %w", cause, err)
		}
		if res.Metadata == nil {
			res.Metadata = map[string]string{}
		}
		res.Metadata["grobid_fallback"] = "true"
		res.Metadata["grobid_fallback_reason"] = cause.Error()
		return res, nil
	}
	return nil, cause
}

func (g *GrobidReader) processFulltextDocument(
	ctx context.Context,
	pdfContent []byte,
	fileName string,
) ([]byte, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	uploadName := strings.TrimSpace(fileName)
	if uploadName == "" {
		uploadName = "document.pdf"
	}
	part, err := writer.CreateFormFile("input", uploadName)
	if err != nil {
		return nil, fmt.Errorf("create multipart file: %w", err)
	}
	if _, err := part.Write(pdfContent); err != nil {
		return nil, fmt.Errorf("write multipart payload: %w", err)
	}
	_ = writer.WriteField("consolidateHeader", g.consolidateHeader)
	_ = writer.WriteField("includeRawCitations", "1")
	if g.teiCoordinates {
		for _, elem := range []string{"head", "p", "figure", "biblStruct"} {
			_ = writer.WriteField("teiCoordinates", elem)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("close multipart writer: %w", err)
	}

	endpointURL := g.endpoint + "/api/processFulltextDocument"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, &body)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", ErrGrobidUnavailable, err)
	}
	httpReq.Header.Set("Content-Type", writer.FormDataContentType())
	httpReq.Header.Set("Accept", "application/xml")

	resp, err := g.client().Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%w: request failed: %v", ErrGrobidUnavailable, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: read response: %v", ErrGrobidUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		snippet := strings.TrimSpace(string(respBytes))
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return nil, fmt.Errorf("%w: HTTP %d: %s", ErrGrobidUnavailable, resp.StatusCode, snippet)
	}
	if len(bytes.TrimSpace(respBytes)) == 0 {
		return nil, fmt.Errorf("%w: empty TEI XML response", ErrGrobidUnavailable)
	}
	return respBytes, nil
}

// --- TEI XML DOM & Converter -----------------------------------------------

type teiNode struct {
	XMLName  xml.Name
	Attrs    []xml.Attr
	Text     string
	Children []*teiNode
}

func parseTEITree(data []byte) (*teiNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	var stack []*teiNode
	var root *teiNode

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			node := &teiNode{
				XMLName: t.Name,
				Attrs:   append([]xml.Attr(nil), t.Attr...),
			}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, node)
			} else {
				root = node
			}
			stack = append(stack, node)
		case xml.CharData:
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, &teiNode{Text: string(t)})
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if root == nil {
		return nil, errors.New("empty XML document")
	}
	return root, nil
}

func (n *teiNode) local() string {
	return n.XMLName.Local
}

func (n *teiNode) attr(name string) string {
	for _, a := range n.Attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func (n *teiNode) findFirst(local string) *teiNode {
	if n == nil {
		return nil
	}
	for _, ch := range n.Children {
		if ch.local() == local {
			return ch
		}
		if found := ch.findFirst(local); found != nil {
			return found
		}
	}
	return nil
}

func (n *teiNode) findAll(local string) []*teiNode {
	if n == nil {
		return nil
	}
	var out []*teiNode
	for _, ch := range n.Children {
		if ch.local() == local {
			out = append(out, ch)
		}
		out = append(out, ch.findAll(local)...)
	}
	return out
}

func (n *teiNode) collectText() string {
	if n == nil {
		return ""
	}
	if n.XMLName.Local == "" {
		return n.Text
	}
	var b strings.Builder
	for _, ch := range n.Children {
		b.WriteString(ch.collectText())
	}
	return b.String()
}

func normalizeInlineSpace(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

type grobidPageDims struct {
	width  float64
	height float64
}

func extractTEIPageDims(root *teiNode) map[int]grobidPageDims {
	dims := map[int]grobidPageDims{}
	facs := root.findFirst("facsimile")
	if facs == nil {
		return dims
	}
	for _, surf := range facs.findAll("surface") {
		pno, err := strconv.Atoi(strings.TrimSpace(surf.attr("n")))
		if err != nil || pno <= 0 {
			continue
		}
		w, wErr := strconv.ParseFloat(strings.TrimSpace(surf.attr("lrx")), 64)
		h, hErr := strconv.ParseFloat(strings.TrimSpace(surf.attr("lry")), 64)
		if wErr == nil && hErr == nil && w > 0 && h > 0 {
			dims[pno] = grobidPageDims{width: w, height: h}
		}
	}
	return dims
}

// parseTEICoords parses GROBID "coords" ("page,x,y,w,h;...") into a [0,1] PDF SourceLocator.
func parseTEICoords(coords string, pageDims map[int]grobidPageDims) *types.SourceLocator {
	coords = strings.TrimSpace(coords)
	if coords == "" {
		return nil
	}
	firstBox := strings.Split(coords, ";")[0]
	parts := strings.Split(firstBox, ",")
	if len(parts) < 5 {
		return nil
	}
	page, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || page <= 0 {
		return nil
	}
	x, err1 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	y, err2 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	w, err3 := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
	h, err4 := strconv.ParseFloat(strings.TrimSpace(parts[4]), 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return nil
	}
	pw, ph := defaultGrobidPageWidthPt, defaultGrobidPageHeightPt
	if d, ok := pageDims[page]; ok && d.width > 0 && d.height > 0 {
		pw, ph = d.width, d.height
	}
	clamp01 := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	return &types.SourceLocator{
		Type:    types.SourceLocatorPDF,
		Mapping: "exact",
		Page:    page,
		BBox: []float64{
			clamp01(x / pw),
			clamp01(y / ph),
			clamp01((x + w) / pw),
			clamp01((y + h) / ph),
		},
	}
}

// ParseGrobidTEI parses a GROBID TEI XML document into structured Markdown,
// section tree metadata, normalized SourceBlocks, and separated References.
func ParseGrobidTEI(teiXML []byte, includeReferences bool) (*GrobidParsedDocument, error) {
	root, err := parseTEITree(teiXML)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(root.local(), "TEI") {
		if tei := root.findFirst("TEI"); tei != nil {
			root = tei
		} else {
			return nil, fmt.Errorf("unexpected TEI root element <%s>", root.local())
		}
	}

	pageDims := extractTEIPageDims(root)
	doc := &GrobidParsedDocument{}

	// 1. Header metadata (title, authors, DOI, PMID, date, abstract)
	header := root.findFirst("teiHeader")
	if header != nil {
		if titleStmt := header.findFirst("titleStmt"); titleStmt != nil {
			if t := titleStmt.findFirst("title"); t != nil {
				doc.Title = normalizeInlineSpace(t.collectText())
			}
		}
		if sourceDesc := header.findFirst("sourceDesc"); sourceDesc != nil {
			for _, idno := range sourceDesc.findAll("idno") {
				switch strings.ToUpper(strings.TrimSpace(idno.attr("type"))) {
				case "DOI":
					if doc.DOI == "" {
						doc.DOI = normalizeInlineSpace(idno.collectText())
					}
				case "PMID":
					if doc.PMID == "" {
						doc.PMID = normalizeInlineSpace(idno.collectText())
					}
				}
			}
			if analytic := sourceDesc.findFirst("analytic"); analytic != nil {
				for _, author := range analytic.findAll("author") {
					if name := formatTEIPersName(author.findFirst("persName")); name != "" {
						doc.Authors = append(doc.Authors, name)
					}
				}
			}
			if imprint := sourceDesc.findFirst("imprint"); imprint != nil {
				if dt := imprint.findFirst("date"); dt != nil {
					doc.PubDate = firstNonEmpty(strings.TrimSpace(dt.attr("when")), normalizeInlineSpace(dt.collectText()))
				}
			}
		}
		if profileDesc := header.findFirst("profileDesc"); profileDesc != nil {
			if abs := profileDesc.findFirst("abstract"); abs != nil {
				doc.Abstract = normalizeInlineSpace(abs.collectText())
			}
		}
	}

	// 2. Assemble body markdown + section tree + source blocks
	var mdParts []string
	runeOffset := 0
	appendBlock := func(part string, loc *types.SourceLocator) (int, int) {
		part = strings.TrimSpace(part)
		if part == "" {
			return runeOffset, runeOffset
		}
		if len(mdParts) > 0 {
			runeOffset += 2 // "\n\n"
		}
		start := runeOffset
		end := start + utf8.RuneCountInString(part)
		mdParts = append(mdParts, part)
		runeOffset = end
		if loc != nil {
			doc.SourceBlocks = append(doc.SourceBlocks, types.SourceBlock{
				Start:   start,
				End:     end,
				Locator: *loc,
			})
		}
		return start, end
	}

	if doc.Title != "" {
		appendBlock("# "+doc.Title, nil)
	}
	if len(doc.Authors) > 0 {
		appendBlock("**Authors:** "+strings.Join(doc.Authors, ", "), nil)
	}
	if doc.DOI != "" {
		appendBlock("**DOI:** "+doc.DOI, nil)
	}
	if doc.Abstract != "" {
		s, e := appendBlock("## Abstract\n\n"+doc.Abstract, nil)
		doc.SectionTree = append(doc.SectionTree, GrobidSectionNode{
			Title:       "Abstract",
			Level:       2,
			SectionType: "abstract",
			Start:       s,
			End:         e,
		})
	}

	textNode := root.findFirst("text")
	if textNode != nil {
		if body := textNode.findFirst("body"); body != nil {
			var walkDiv func(div *teiNode, depth int)
			walkDiv = func(div *teiNode, depth int) {
				if strings.EqualFold(strings.TrimSpace(div.attr("type")), "references") {
					doc.References = append(doc.References, extractTEIReferences(div)...)
					return
				}
				level := depth
				if level < 2 {
					level = 2
				}
				if level > 6 {
					level = 6
				}
				var secTitle, secNum string
				secStart := -1
				secEnd := -1

				for _, ch := range div.Children {
					switch ch.local() {
					case "head":
						secNum = strings.TrimSpace(ch.attr("n"))
						secTitle = normalizeInlineSpace(ch.collectText())
						heading := secTitle
						if secNum != "" && !strings.HasPrefix(heading, secNum) {
							heading = secNum + " " + heading
						}
						if heading != "" {
							s, e := appendBlock(strings.Repeat("#", level)+" "+heading, parseTEICoords(ch.attr("coords"), pageDims))
							if secStart < 0 {
								secStart = s
							}
							secEnd = e
						}
					case "p":
						txt := normalizeInlineSpace(ch.collectText())
						if txt != "" {
							s, e := appendBlock(txt, parseTEICoords(ch.attr("coords"), pageDims))
							if secStart < 0 {
								secStart = s
							}
							secEnd = e
						}
					case "formula":
						txt := normalizeInlineSpace(ch.collectText())
						if txt != "" {
							s, e := appendBlock("$$\n"+txt+"\n$$", parseTEICoords(ch.attr("coords"), pageDims))
							if secStart < 0 {
								secStart = s
							}
							secEnd = e
						}
					case "figure":
						figText := formatTEIFigure(ch)
						if figText != "" {
							s, e := appendBlock(figText, parseTEICoords(ch.attr("coords"), pageDims))
							if secStart < 0 {
								secStart = s
							}
							secEnd = e
						}
					case "div":
						walkDiv(ch, level+1)
					}
				}
				if secTitle != "" && secStart >= 0 {
					doc.SectionTree = append(doc.SectionTree, GrobidSectionNode{
						Number:      secNum,
						Title:       secTitle,
						Level:       level,
						SectionType: "body",
						Start:       secStart,
						End:         secEnd,
					})
				}
			}

			for _, ch := range body.Children {
				switch ch.local() {
				case "div":
					walkDiv(ch, 2)
				case "p":
					txt := normalizeInlineSpace(ch.collectText())
					if txt != "" {
						appendBlock(txt, parseTEICoords(ch.attr("coords"), pageDims))
					}
				}
			}
		}

		// 3. Separate References from <back> (<div type="references"> / <listBibl>)
		if back := textNode.findFirst("back"); back != nil {
			doc.References = append(doc.References, extractTEIReferences(back)...)
		}
	}

	// Optionally append separated references only when explicitly requested.
	if includeReferences && len(doc.References) > 0 {
		var refLines []string
		refLines = append(refLines, "## References")
		for idx, ref := range doc.References {
			line := ref.RawText
			if line == "" {
				var parts []string
				if len(ref.Authors) > 0 {
					parts = append(parts, strings.Join(ref.Authors, ", "))
				}
				if ref.Year != "" {
					parts = append(parts, "("+ref.Year+")")
				}
				if ref.Title != "" {
					parts = append(parts, ref.Title)
				}
				if ref.DOI != "" {
					parts = append(parts, "DOI: "+ref.DOI)
				}
				line = strings.Join(parts, " ")
			}
			refLines = append(refLines, fmt.Sprintf("%d. %s", idx+1, line))
		}
		s, e := appendBlock(strings.Join(refLines, "\n"), nil)
		doc.SectionTree = append(doc.SectionTree, GrobidSectionNode{
			Title:       "References",
			Level:       2,
			SectionType: "references",
			Start:       s,
			End:         e,
		})
	}

	doc.BodyMarkdown = strings.Join(mdParts, "\n\n")
	if strings.TrimSpace(doc.BodyMarkdown) == "" {
		return nil, errors.New("GROBID TEI XML contained no extractable body content")
	}
	return doc, nil
}

func formatTEIPersName(pers *teiNode) string {
	if pers == nil {
		return ""
	}
	var parts []string
	for _, fn := range pers.findAll("forename") {
		if t := normalizeInlineSpace(fn.collectText()); t != "" {
			parts = append(parts, t)
		}
	}
	if sn := pers.findFirst("surname"); sn != nil {
		if t := normalizeInlineSpace(sn.collectText()); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return normalizeInlineSpace(pers.collectText())
	}
	return strings.Join(parts, " ")
}

func formatTEIFigure(fig *teiNode) string {
	var parts []string
	if head := fig.findFirst("head"); head != nil {
		if t := normalizeInlineSpace(head.collectText()); t != "" {
			parts = append(parts, "**"+t+"**")
		}
	}
	if desc := fig.findFirst("figDesc"); desc != nil {
		if t := normalizeInlineSpace(desc.collectText()); t != "" {
			parts = append(parts, t)
		}
	}
	if tbl := fig.findFirst("table"); tbl != nil {
		var rows [][]string
		for _, row := range tbl.findAll("row") {
			var cells []string
			for _, cell := range row.findAll("cell") {
				cells = append(cells, strings.ReplaceAll(normalizeInlineSpace(cell.collectText()), "|", `\|`))
			}
			if len(cells) > 0 {
				rows = append(rows, cells)
			}
		}
		if len(rows) > 0 {
			width := 0
			for _, r := range rows {
				if len(r) > width {
					width = len(r)
				}
			}
			var tblLines []string
			for i, r := range rows {
				for len(r) < width {
					r = append(r, "")
				}
				tblLines = append(tblLines, "| "+strings.Join(r, " | ")+" |")
				if i == 0 {
					seps := make([]string, width)
					for j := range seps {
						seps[j] = "---"
					}
					tblLines = append(tblLines, "| "+strings.Join(seps, " | ")+" |")
				}
			}
			parts = append(parts, strings.Join(tblLines, "\n"))
		}
	}
	return strings.Join(parts, "\n\n")
}

func extractTEIReferences(container *teiNode) []GrobidReference {
	if container == nil {
		return nil
	}
	var refs []GrobidReference
	for _, bibl := range container.findAll("biblStruct") {
		ref := GrobidReference{
			ID: bibl.attr("id"),
		}
		for _, author := range bibl.findAll("author") {
			if name := formatTEIPersName(author.findFirst("persName")); name != "" {
				ref.Authors = append(ref.Authors, name)
			}
		}
		if title := bibl.findFirst("title"); title != nil {
			ref.Title = normalizeInlineSpace(title.collectText())
		}
		if dt := bibl.findFirst("date"); dt != nil {
			ref.Year = firstNonEmpty(strings.TrimSpace(dt.attr("when")), normalizeInlineSpace(dt.collectText()))
		}
		for _, idno := range bibl.findAll("idno") {
			if strings.EqualFold(strings.TrimSpace(idno.attr("type")), "DOI") {
				ref.DOI = normalizeInlineSpace(idno.collectText())
				break
			}
		}
		for _, note := range bibl.findAll("note") {
			if strings.EqualFold(strings.TrimSpace(note.attr("type")), "raw_reference") {
				ref.RawText = normalizeInlineSpace(note.collectText())
				break
			}
		}
		if ref.Title != "" || ref.RawText != "" || len(ref.Authors) > 0 {
			refs = append(refs, ref)
		}
	}
	return refs
}
