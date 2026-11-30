package docparser

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

const sampleAgronomyTEIXML = `<?xml version="1.0" encoding="UTF-8"?>
<TEI xmlns="http://www.tei-c.org/ns/1.0">
  <teiHeader>
    <fileDesc>
      <titleStmt>
        <title level="a" type="main">Sucrose Accumulation and Smut Resistance in Sugarcane Cultivar ROC22</title>
      </titleStmt>
      <sourceDesc>
        <biblStruct>
          <analytic>
            <author><persName><forename>Lin</forename><surname>Chen</surname></persName></author>
            <author><persName><forename>Wei</forename><surname>Huang</surname></persName></author>
            <idno type="DOI">10.1016/j.fcr.2025.109412</idno>
            <idno type="PMID">39812345</idno>
          </analytic>
          <monogr>
            <imprint><date when="2025-03">March 2025</date></imprint>
          </monogr>
        </biblStruct>
      </sourceDesc>
    </fileDesc>
    <profileDesc>
      <abstract>
        <p>Field trials in Guangxi evaluated ROC22 sucrose content and Sporisorium scitamineum resistance.</p>
      </abstract>
    </profileDesc>
  </teiHeader>
  <facsimile>
    <surface n="1" lrx="595" lry="842"/>
    <surface n="2" lrx="595" lry="842"/>
  </facsimile>
  <text>
    <body>
      <div>
        <head n="1." coords="1,72,120,200,18">Introduction</head>
        <p coords="1,72,150,450,45">Sugarcane (Saccharum spp. hybrid) cultivar ROC22 is widely cultivated in southern China.</p>
      </div>
      <div>
        <head n="2." coords="2,72,100,240,18">Results and Discussion</head>
        <p coords="2,72,135,450,40">Mean cane yield reached 104.2 t/ha with 14.8% sucrose under drip fertigation.</p>
        <figure type="table" coords="2,72,200,450,120">
          <head>Table 1 Yield comparison</head>
          <table>
            <row><cell>Cultivar</cell><cell>Yield (t/ha)</cell><cell>Sucrose (%)</cell></row>
            <row><cell>ROC22</cell><cell>104.2</cell><cell>14.8</cell></row>
          </table>
        </figure>
      </div>
    </body>
    <back>
      <div type="references">
        <listBibl>
          <biblStruct xml:id="b0">
            <analytic>
              <title>Global sugarcane genomics review</title>
              <author><persName><forename>A.</forename><surname>Smith</surname></persName></author>
              <idno type="DOI">10.1000/ref.001</idno>
            </analytic>
            <monogr><imprint><date when="2021">2021</date></imprint></monogr>
            <note type="raw_reference">Smith A. (2021) Global sugarcane genomics review. Plant J. 108:1-15.</note>
          </biblStruct>
          <biblStruct xml:id="b1">
            <analytic>
              <title>Smut resistance QTL mapping in Saccharum</title>
              <author><persName><forename>B.</forename><surname>Li</surname></persName></author>
            </analytic>
            <monogr><imprint><date when="2023">2023</date></imprint></monogr>
            <note type="raw_reference">Li B. (2023) Smut resistance QTL mapping in Saccharum. Theor Appl Genet.</note>
          </biblStruct>
        </listBibl>
      </div>
    </back>
  </text>
</TEI>`

type stubFallbackReader struct {
	called bool
	result *types.ReadResult
	err    error
}

func (s *stubFallbackReader) Read(_ context.Context, _ *types.ReadRequest) (*types.ReadResult, error) {
	s.called = true
	return s.result, s.err
}

func TestGrobidEngineRegisteredAndPreservesMinerU(t *testing.T) {
	engines := ListAllEngines(true, nil, nil)
	names := make(map[string]types.ParserEngineInfo, len(engines))
	for _, e := range engines {
		names[e.Name] = e
	}
	require.Contains(t, names, GrobidEngineName)
	require.Contains(t, names, MinerUEngineName)
	require.Equal(t, []string{"pdf"}, names[GrobidEngineName].FileTypes)
	require.False(t, names[GrobidEngineName].Available)
}

func TestGrobidReaderParsesTEIAndSeparatesReferences(t *testing.T) {
	allowLoopbackSSRF(t)
	var capturedPath string
	var capturedFilename string
	var capturedConsolidate string
	var capturedCoords []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/isalive":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("true"))
			return
		case "/api/processFulltextDocument":
			capturedPath = r.URL.Path
			require.NoError(t, r.ParseMultipartForm(10<<20))
			capturedConsolidate = r.FormValue("consolidateHeader")
			capturedCoords = r.MultipartForm.Value["teiCoordinates"]
			file, header, err := r.FormFile("input")
			require.NoError(t, err)
			capturedFilename = header.Filename
			payload, err := io.ReadAll(file)
			require.NoError(t, err)
			require.Equal(t, "%PDF-1.7 sample", string(payload))
			_ = file.Close()
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(sampleAgronomyTEIXML))
			return
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	reader := NewGrobidReader(map[string]string{
		"grobid_endpoint": srv.URL,
	}, nil)
	reader.httpClient = srv.Client()

	res, err := reader.Read(context.Background(), &types.ReadRequest{
		FileContent: []byte("%PDF-1.7 sample"),
		FileName:    "roc22_smut.pdf",
		FileType:    "pdf",
	})
	require.NoError(t, err)
	require.Equal(t, "/api/processFulltextDocument", capturedPath)
	require.Equal(t, "roc22_smut.pdf", capturedFilename)
	require.Equal(t, "1", capturedConsolidate)
	require.Contains(t, capturedCoords, "p")

	// Body contains structured sections and table, NOT bibliography entries
	require.Contains(t, res.MarkdownContent, "# Sucrose Accumulation and Smut Resistance in Sugarcane Cultivar ROC22")
	require.Contains(t, res.MarkdownContent, "## 1. Introduction")
	require.Contains(t, res.MarkdownContent, "## 2. Results and Discussion")
	require.Contains(t, res.MarkdownContent, "| ROC22 | 104.2 | 14.8 |")
	require.NotContains(t, res.MarkdownContent, "Global sugarcane genomics review")
	require.NotContains(t, res.MarkdownContent, "Smut resistance QTL mapping")

	// Metadata carries DOI, PMID, separated references, and section tree
	require.Equal(t, GrobidEngineName, res.Metadata["parse_engine"])
	require.Equal(t, "10.1016/j.fcr.2025.109412", res.Metadata["doi"])
	require.Equal(t, "39812345", res.Metadata["pmid"])
	require.Equal(t, "true", res.Metadata["references_separated"])
	require.Equal(t, "2", res.Metadata["references_count"])

	var sectionTree []GrobidSectionNode
	require.NoError(t, json.Unmarshal([]byte(res.Metadata["section_tree"]), &sectionTree))
	require.GreaterOrEqual(t, len(sectionTree), 3) // Abstract + 2 body sections

	var refs []GrobidReference
	require.NoError(t, json.Unmarshal([]byte(res.Metadata["references_json"]), &refs))
	require.Len(t, refs, 2)
	require.Equal(t, "10.1000/ref.001", refs[0].DOI)

	// Coordinates converted to normalized [0,1] PDF SourceBlocks
	require.NotEmpty(t, res.SourceBlocks)
	for _, blk := range res.SourceBlocks {
		require.Equal(t, types.SourceLocatorPDF, blk.Locator.Type)
		require.GreaterOrEqual(t, blk.Locator.Page, 1)
		require.Len(t, blk.Locator.BBox, 4)
		require.GreaterOrEqual(t, blk.Locator.BBox[0], 0.0)
		require.LessOrEqual(t, blk.Locator.BBox[2], 1.0)
		require.GreaterOrEqual(t, blk.Locator.BBox[1], 0.0)
		require.LessOrEqual(t, blk.Locator.BBox[3], 1.0)
	}
}

func TestGrobidReaderUnavailableReturnsExplicitErrorOrFallsBack(t *testing.T) {
	allowLoopbackSSRF(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "GROBID overloaded", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	req := &types.ReadRequest{
		FileContent: []byte("%PDF-1.7 sample"),
		FileName:    "paper.pdf",
		FileType:    "pdf",
	}

	// Default policy: explicit structured error
	strictReader := NewGrobidReader(map[string]string{
		"grobid_endpoint": srv.URL,
	}, nil)
	strictReader.httpClient = srv.Client()

	res, err := strictReader.Read(context.Background(), req)
	require.Nil(t, res)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrGrobidUnavailable))
	require.True(t, strings.Contains(err.Error(), "HTTP 503"))

	// Fallback policy: transparently falls back and annotates metadata
	fb := &stubFallbackReader{
		result: &types.ReadResult{
			MarkdownContent: "Fallback extracted body text",
			Metadata:        map[string]string{"parse_engine": BuiltinEngineName},
		},
	}
	fallbackReader := NewGrobidReader(map[string]string{
		"grobid_endpoint":        srv.URL,
		"grobid_fallback_policy": "fallback",
	}, fb)
	fallbackReader.httpClient = srv.Client()

	fbRes, fbErr := fallbackReader.Read(context.Background(), req)
	require.NoError(t, fbErr)
	require.True(t, fb.called)
	require.Equal(t, "Fallback extracted body text", fbRes.MarkdownContent)
	require.Equal(t, "true", fbRes.Metadata["grobid_fallback"])
	require.Contains(t, fbRes.Metadata["grobid_fallback_reason"], "ERR_GROBID_UNAVAILABLE")
}
