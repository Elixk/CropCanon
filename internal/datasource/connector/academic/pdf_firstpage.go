// SPDX-License-Identifier: MIT
package academic

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/hex"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxFirstPageUncompressedBytes = 2 << 20 // 2 MiB decompression cap for zip-bomb safety
	maxPDFIndexedObjects          = 200000
	maxPDFPageTreeDepth           = 64
	maxPDFPageTreeNodes           = 4096
	maxPDFPageContentStreams      = 64
	maxPDFDictBytes               = 65536
	maxPDFLiteralBytes            = 65536
	maxPDFArrayBytes              = 65536
)

type pdfObjRef struct {
	num int
	gen int
}

type pdfObject struct {
	ref        pdfObjRef
	order      int
	dictBytes  []byte
	rawBody    []byte
	streamData []byte
	hasStream  bool
}

type pdfDocumentIndex struct {
	objects     map[pdfObjRef]*pdfObject
	orderedRefs []pdfObjRef
	rootRef     pdfObjRef
	hasRoot     bool
	infoRef     pdfObjRef
	hasInfo     bool
}

type pdfIdentitySignals struct {
	FirstPageText  string
	ExplicitTitles []string
	MetadataText   string
	PagesFound     bool
}

var (
	pdfRefKeyRe    = regexp.MustCompile(`(?s)/([A-Za-z0-9]+)\s+(\d+)\s+(\d+)\s+R\b`)
	pdfTypeValueRe = regexp.MustCompile(`/Type\s*/([A-Za-z0-9]+)`)
	pdfFilterKeyRe = regexp.MustCompile(`/Filter\s*(?:\[([^\]]+)\]|/([A-Za-z0-9]+))`)
	pdfIntKeyRe    = regexp.MustCompile(`/([A-Za-z0-9]+)\s+(\d+)\b`)
)

// extractPDFIdentitySignals parses indirect PDF objects in bounded memory,
// walks /Root -> /Pages -> first leaf /Page, decompresses its /Contents
// streams up to 2 MiB total, and extracts readable first-page text alongside
// decoded /Title and non-stream metadata signals.
func extractPDFIdentitySignals(data []byte) pdfIdentitySignals {
	doc := indexPDFObjects(data)
	budget := maxFirstPageUncompressedBytes
	expandPDFObjectStreams(doc, data, &budget)

	var signals pdfIdentitySignals

	// Gather decoded /Title and metadata text from /Info and non-stream objects.
	titleSeen := make(map[string]struct{})
	addTitle := func(t string) {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			return
		}
		if _, exists := titleSeen[trimmed]; !exists {
			titleSeen[trimmed] = struct{}{}
			signals.ExplicitTitles = append(signals.ExplicitTitles, trimmed)
		}
	}

	var metaSB strings.Builder
	if doc.hasInfo {
		if infoObj, ok := doc.objects[doc.infoRef]; ok {
			for _, t := range extractPDFTitleStrings(infoObj.rawBody) {
				addTitle(t)
			}
			metaSB.WriteByte(' ')
			metaSB.Write(infoObj.rawBody)
		}
	}

	// Scan head+tail non-stream slices so synthetic single-object test PDFs and
	// standard /Info dicts at the end of a file are both covered cleanly.
	headSlice := data
	if len(headSlice) > 65536 {
		headSlice = headSlice[:65536]
	}
	nonStreamHead := stripPDFBinaryStreams(headSlice)
	for _, t := range extractPDFTitleStrings(nonStreamHead) {
		addTitle(t)
	}
	metaSB.WriteByte(' ')
	metaSB.Write(nonStreamHead)

	if len(data) > 65536 {
		tailStart := len(data) - 65536
		if tailStart < 65536 {
			tailStart = 65536
		}
		nonStreamTail := stripPDFBinaryStreams(data[tailStart:])
		for _, t := range extractPDFTitleStrings(nonStreamTail) {
			addTitle(t)
		}
		metaSB.WriteByte(' ')
		metaSB.Write(nonStreamTail)
	}

	// Also check indexed /Title objects if not already seen in head/tail windows.
	for _, ref := range doc.orderedRefs {
		obj := doc.objects[ref]
		if obj == nil || obj.hasStream {
			continue
		}
		if bytes.Contains(obj.rawBody, []byte("/Title")) {
			for _, t := range extractPDFTitleStrings(obj.rawBody) {
				addTitle(t)
			}
		}
	}
	for _, t := range signals.ExplicitTitles {
		metaSB.WriteByte(' ')
		metaSB.WriteString(t)
	}
	signals.MetadataText = metaSB.String()

	// Locate first leaf /Page via /Pages tree and extract its /Contents text.
	firstPage := findFirstLeafPage(doc)
	if firstPage == nil {
		return signals
	}
	signals.PagesFound = true

	fontCMaps := extractPageFontCMaps(doc, firstPage, &budget)
	contentRefs := extractPageContentRefs(doc, firstPage)
	if len(contentRefs) == 0 {
		return signals
	}

	var pageTextSB strings.Builder
	var textState pdfContentTextState
	if fontCMaps != nil {
		textState.activeCMap = fontCMaps.fallback
	}
	for i, cRef := range contentRefs {
		if i >= maxPDFPageContentStreams || budget <= 0 {
			break
		}
		streamObj, ok := doc.objects[cRef]
		if !ok || !streamObj.hasStream {
			continue
		}
		decoded, ok := decodePDFStream(streamObj.dictBytes, streamObj.streamData, &budget)
		if !ok || len(decoded) == 0 {
			continue
		}
		chunkText := extractTextFromPDFContentStreamWithState(decoded, fontCMaps, &textState)
		if chunkText != "" {
			if pageTextSB.Len() > 0 {
				pageTextSB.WriteByte(' ')
			}
			pageTextSB.WriteString(chunkText)
		}
	}

	signals.FirstPageText = strings.Join(strings.Fields(pageTextSB.String()), " ")
	return signals
}

func indexPDFObjects(data []byte) *pdfDocumentIndex {
	doc := &pdfDocumentIndex{
		objects: make(map[pdfObjRef]*pdfObject),
	}

	i := 0
	n := len(data)
	scannedObjs := 0
	noCloseDictUntil := -1
	for i < n && scannedObjs < maxPDFIndexedObjects && len(doc.orderedRefs) < maxPDFIndexedObjects {
		// Detect "trailer" dictionary outside streams without quadratic re-scanning.
		if bytes.HasPrefix(data[i:], []byte("trailer")) && (i == 0 || isPDFDelimiterOrSpace(data[i-1])) {
			after := i + len("trailer")
			if after < n && isPDFDelimiterOrSpace(data[after]) {
				if after >= noCloseDictUntil {
					dict, endPos, ok, noClose := extractFirstDictBounded(data, after)
					if noClose > noCloseDictUntil {
						noCloseDictUntil = noClose
					}
					if ok {
						parseTrailerRefs(dict, doc)
						i = endPos
						continue
					}
				}
				i = after
				continue
			}
		}

		ref, bodyStart, ok := matchPDFObjHeader(data, i)
		if !ok {
			i++
			continue
		}
		scannedObjs++

		dictBytes, streamData, rawBody, hasStream, nextPos := parsePDFObjectBodyBounded(data, bodyStart, &noCloseDictUntil)
		obj := &pdfObject{
			ref:        ref,
			order:      len(doc.orderedRefs),
			dictBytes:  dictBytes,
			rawBody:    rawBody,
			streamData: streamData,
			hasStream:  hasStream,
		}
		if _, exists := doc.objects[ref]; !exists {
			doc.orderedRefs = append(doc.orderedRefs, ref)
		}
		doc.objects[ref] = obj

		// PDF 1.5+ cross-reference streams carry /Root and /Info directly.
		if hasStream && len(dictBytes) > 0 && pdfDictHasType(dictBytes, "XRef") {
			parseTrailerRefs(dictBytes, doc)
		}

		if nextPos <= i {
			i++
		} else {
			i = nextPos
		}
	}

	return doc
}

func matchPDFObjHeader(data []byte, pos int) (pdfObjRef, int, bool) {
	n := len(data)
	if pos >= n || data[pos] < '0' || data[pos] > '9' {
		return pdfObjRef{}, 0, false
	}
	if pos > 0 && !isPDFLineOrSpace(data[pos-1]) {
		return pdfObjRef{}, 0, false
	}

	// Parse object number.
	p := pos
	numEnd := p
	for numEnd < n && numEnd-p < 10 && data[numEnd] >= '0' && data[numEnd] <= '9' {
		numEnd++
	}
	if numEnd == p || numEnd >= n || !isPDFSpace(data[numEnd]) {
		return pdfObjRef{}, 0, false
	}
	objNum, err := strconv.Atoi(string(data[p:numEnd]))
	if err != nil || objNum <= 0 {
		return pdfObjRef{}, 0, false
	}

	// Skip whitespace between objNum and genNum.
	p = skipPDFSpaces(data, numEnd)
	genStart := p
	for p < n && p-genStart < 6 && data[p] >= '0' && data[p] <= '9' {
		p++
	}
	if p == genStart || p >= n || !isPDFSpace(data[p]) {
		return pdfObjRef{}, 0, false
	}
	genNum, err := strconv.Atoi(string(data[genStart:p]))
	if err != nil || genNum < 0 {
		return pdfObjRef{}, 0, false
	}

	// Skip whitespace before "obj".
	p = skipPDFSpaces(data, p)
	if p+3 > n || !bytes.Equal(data[p:p+3], []byte("obj")) {
		return pdfObjRef{}, 0, false
	}
	afterObj := p + 3
	if afterObj < n && !isPDFDelimiterOrSpace(data[afterObj]) {
		return pdfObjRef{}, 0, false
	}
	return pdfObjRef{num: objNum, gen: genNum}, afterObj, true
}

func parsePDFObjectBodyBounded(data []byte, bodyStart int, noCloseDictUntil *int) (dictBytes, streamData, rawBody []byte, hasStream bool, nextPos int) {
	n := len(data)
	p := skipPDFSpacesAndComments(data, bodyStart)

	if p+1 < n && data[p] == '<' && data[p+1] == '<' && (noCloseDictUntil == nil || p >= *noCloseDictUntil) {
		d, dEnd, ok, noClose := extractFirstDictBounded(data, p)
		if noCloseDictUntil != nil && noClose > *noCloseDictUntil {
			*noCloseDictUntil = noClose
		}
		if ok {
			dictBytes = d
			p = skipPDFSpacesAndComments(data, dEnd)
			if p+6 <= n && bytes.Equal(data[p:p+6], []byte("stream")) &&
				(p+6 == n || data[p+6] == '\r' || data[p+6] == '\n') {
				sStart := p + 6
				if sStart < n && data[sStart] == '\r' {
					sStart++
				}
				if sStart < n && data[sStart] == '\n' {
					sStart++
				}
				sEnd, afterEndStream := locatePDFStreamEnd(data, sStart, dictBytes)
				streamData = data[sStart:sEnd]
				hasStream = true
				rawBody = data[bodyStart:p]
				endObjPos := locateEndObj(data, afterEndStream)
				return dictBytes, streamData, rawBody, true, endObjPos
			}
		}
	}

	endObjPos := locateEndObj(data, bodyStart)
	rawEnd := endObjPos
	if rawEnd > bodyStart {
		// Trim trailing "endobj" keyword if included.
		if idx := bytes.LastIndex(data[bodyStart:rawEnd], []byte("endobj")); idx >= 0 {
			rawEnd = bodyStart + idx
		}
	}
	rawBody = data[bodyStart:rawEnd]
	return dictBytes, nil, rawBody, false, endObjPos
}

func locatePDFStreamEnd(data []byte, streamStart int, dictBytes []byte) (streamEnd int, afterEndStream int) {
	n := len(data)
	if length, ok := parseDirectStreamLength(dictBytes); ok && length >= 0 && streamStart+length <= n {
		candidate := streamStart + length
		probe := candidate
		for probe < n && probe < candidate+4 && (data[probe] == '\r' || data[probe] == '\n' || data[probe] == ' ') {
			probe++
		}
		if probe+9 <= n && bytes.Equal(data[probe:probe+9], []byte("endstream")) {
			return candidate, probe + 9
		}
	}

	relEnd := bytes.Index(data[streamStart:], []byte("endstream"))
	if relEnd < 0 {
		return n, n
	}
	sEnd := streamStart + relEnd
	if sEnd > streamStart && data[sEnd-1] == '\n' {
		sEnd--
		if sEnd > streamStart && data[sEnd-1] == '\r' {
			sEnd--
		}
	} else if sEnd > streamStart && data[sEnd-1] == '\r' {
		sEnd--
	}
	return sEnd, streamStart + relEnd + len("endstream")
}

func locateEndObj(data []byte, start int) int {
	n := len(data)
	p := start
	for p < n {
		idx := bytes.Index(data[p:], []byte("endobj"))
		if idx < 0 {
			return n
		}
		abs := p + idx
		beforeOK := abs == 0 || isPDFDelimiterOrSpace(data[abs-1])
		afterPos := abs + len("endobj")
		afterOK := afterPos >= n || isPDFDelimiterOrSpace(data[afterPos])
		if beforeOK && afterOK {
			return afterPos
		}
		p = abs + len("endobj")
	}
	return n
}

func parseDirectStreamLength(dictBytes []byte) (int, bool) {
	// Find /Length N not followed by "0 R".
	idx := 0
	for idx < len(dictBytes) {
		pos := bytes.Index(dictBytes[idx:], []byte("/Length"))
		if pos < 0 {
			return 0, false
		}
		p := idx + pos + len("/Length")
		if p < len(dictBytes) && isPDFDelimiterOrSpace(dictBytes[p]) {
			p = skipPDFSpaces(dictBytes, p)
			dStart := p
			for p < len(dictBytes) && dictBytes[p] >= '0' && dictBytes[p] <= '9' {
				p++
			}
			if p > dStart {
				val, err := strconv.Atoi(string(dictBytes[dStart:p]))
				if err == nil {
					// Make sure it's not an indirect ref like "/Length 12 0 R".
					afterNum := skipPDFSpaces(dictBytes, p)
					gStart := afterNum
					for afterNum < len(dictBytes) && dictBytes[afterNum] >= '0' && dictBytes[afterNum] <= '9' {
						afterNum++
					}
					if afterNum > gStart {
						afterGen := skipPDFSpaces(dictBytes, afterNum)
						if afterGen < len(dictBytes) && dictBytes[afterGen] == 'R' {
							idx = idx + pos + len("/Length")
							continue
						}
					}
					return val, true
				}
			}
		}
		idx = idx + pos + len("/Length")
	}
	return 0, false
}

func extractFirstDict(data []byte, start int) ([]byte, int, bool) {
	dict, endPos, ok, _ := extractFirstDictBounded(data, start)
	return dict, endPos, ok
}

// extractFirstDictBounded parses a << ... >> dictionary bounded by maxPDFDictBytes.
// When unclosed with zero ">>" seen in the scanned window, it returns noCloseUntil
// so callers advance linearly in O(N) without quadratic re-scanning.
func extractFirstDictBounded(data []byte, start int) ([]byte, int, bool, int) {
	n := len(data)
	p := skipPDFSpacesAndComments(data, start)
	if p+1 >= n || data[p] != '<' || data[p+1] != '<' {
		return nil, start, false, -1
	}
	depth := 0
	dictStart := p
	limit := n
	if p+maxPDFDictBytes < limit {
		limit = p + maxPDFDictBytes
	}
	sawDoubleGT := false
	for p < limit {
		switch data[p] {
		case '(':
			_, consumed, terminated := readPDFLiteralStringBoundedMax(data[p:limit], maxPDFLiteralBytes)
			if !terminated || consumed <= 0 {
				if !sawDoubleGT {
					return nil, start, false, limit
				}
				return nil, start, false, -1
			}
			p += consumed
			continue
		case '<':
			if p+1 < limit && data[p+1] == '<' {
				depth++
				p += 2
				continue
			}
		case '>':
			if p+1 < limit && data[p+1] == '>' {
				sawDoubleGT = true
				depth--
				p += 2
				if depth == 0 {
					return data[dictStart:p], p, true, -1
				}
				continue
			}
		}
		p++
	}
	if !sawDoubleGT {
		return nil, start, false, p
	}
	return nil, start, false, -1
}

func parseTrailerRefs(dict []byte, doc *pdfDocumentIndex) {
	if ref, ok := parseDictIndirectRef(dict, "Root"); ok {
		doc.rootRef = ref
		doc.hasRoot = true
	}
	if ref, ok := parseDictIndirectRef(dict, "Info"); ok {
		doc.infoRef = ref
		doc.hasInfo = true
	}
}

func parseDictIndirectRef(dict []byte, key string) (pdfObjRef, bool) {
	matches := pdfRefKeyRe.FindAllSubmatch(dict, -1)
	for _, m := range matches {
		if string(m[1]) == key {
			num, err1 := strconv.Atoi(string(m[2]))
			gen, err2 := strconv.Atoi(string(m[3]))
			if err1 == nil && err2 == nil && num > 0 && gen >= 0 {
				return pdfObjRef{num: num, gen: gen}, true
			}
		}
	}
	return pdfObjRef{}, false
}

func pdfDictHasType(dict []byte, want string) bool {
	matches := pdfTypeValueRe.FindAllSubmatch(dict, -1)
	for _, m := range matches {
		if string(m[1]) == want {
			return true
		}
	}
	return false
}

func expandPDFObjectStreams(doc *pdfDocumentIndex, _ []byte, budget *int) {
	for _, ref := range append([]pdfObjRef(nil), doc.orderedRefs...) {
		if *budget <= 0 || len(doc.orderedRefs) >= maxPDFIndexedObjects {
			break
		}
		obj := doc.objects[ref]
		if obj == nil || !obj.hasStream || len(obj.dictBytes) == 0 {
			continue
		}
		if !pdfDictHasType(obj.dictBytes, "ObjStm") {
			continue
		}
		nCount, okN := parseDictInt(obj.dictBytes, "N")
		firstOff, okF := parseDictInt(obj.dictBytes, "First")
		if !okN || !okF || nCount <= 0 || nCount > 10000 || firstOff <= 0 {
			continue
		}
		plain, ok := decodePDFStream(obj.dictBytes, obj.streamData, budget)
		if !ok || firstOff > len(plain) {
			continue
		}
		fields := strings.Fields(string(plain[:firstOff]))
		if len(fields) < nCount*2 {
			continue
		}
		type stmEntry struct {
			num int
			off int
		}
		entries := make([]stmEntry, 0, nCount)
		for i := 0; i < nCount; i++ {
			num, err1 := strconv.Atoi(fields[2*i])
			off, err2 := strconv.Atoi(fields[2*i+1])
			if err1 != nil || err2 != nil || num <= 0 || off < 0 || firstOff+off > len(plain) {
				continue
			}
			entries = append(entries, stmEntry{num: num, off: firstOff + off})
		}
		for i, ent := range entries {
			end := len(plain)
			if i+1 < len(entries) && entries[i+1].off >= ent.off {
				end = entries[i+1].off
			}
			subSlice := plain[ent.off:end]
			subRef := pdfObjRef{num: ent.num, gen: 0}
			if _, exists := doc.objects[subRef]; exists {
				continue
			}
			dict, _, _ := extractFirstDict(subSlice, 0)
			subObj := &pdfObject{
				ref:       subRef,
				order:     len(doc.orderedRefs),
				dictBytes: dict,
				rawBody:   subSlice,
			}
			doc.orderedRefs = append(doc.orderedRefs, subRef)
			doc.objects[subRef] = subObj
		}
	}
}

func parseDictInt(dict []byte, key string) (int, bool) {
	matches := pdfIntKeyRe.FindAllSubmatch(dict, -1)
	for _, m := range matches {
		if string(m[1]) == key {
			val, err := strconv.Atoi(string(m[2]))
			if err == nil {
				return val, true
			}
		}
	}
	return 0, false
}

func findFirstLeafPage(doc *pdfDocumentIndex) *pdfObject {
	var catalog *pdfObject
	if doc.hasRoot {
		catalog = doc.objects[doc.rootRef]
	}
	if catalog == nil {
		for _, ref := range doc.orderedRefs {
			obj := doc.objects[ref]
			if obj != nil && pdfDictHasType(obj.dictBytes, "Catalog") {
				catalog = obj
				break
			}
		}
	}

	if catalog != nil {
		if pagesRef, ok := parseDictIndirectRef(catalog.dictBytes, "Pages"); ok {
			visited := make(map[pdfObjRef]bool)
			nodes := 0
			if page := walkPagesTree(doc, pagesRef, visited, 0, &nodes); page != nil {
				return page
			}
		}
	}

	// Fallback if catalog/pages tree is missing or partial: pick first leaf /Page object.
	for _, ref := range doc.orderedRefs {
		obj := doc.objects[ref]
		if obj != nil && pdfDictHasType(obj.dictBytes, "Page") {
			return obj
		}
	}
	return nil
}

func walkPagesTree(doc *pdfDocumentIndex, ref pdfObjRef, visited map[pdfObjRef]bool, depth int, nodes *int) *pdfObject {
	if depth > maxPDFPageTreeDepth || *nodes > maxPDFPageTreeNodes || visited[ref] {
		return nil
	}
	visited[ref] = true
	*nodes++

	obj := doc.objects[ref]
	if obj == nil {
		return nil
	}
	if pdfDictHasType(obj.dictBytes, "Page") {
		return obj
	}

	kidsRefs := extractDictRefList(doc, obj.dictBytes, "Kids")
	if len(kidsRefs) == 0 && !pdfDictHasType(obj.dictBytes, "Pages") {
		// Leaf page without explicit /Type when /Contents is present.
		if bytes.Contains(obj.dictBytes, []byte("/Contents")) {
			return obj
		}
		return nil
	}

	for _, kid := range kidsRefs {
		if leaf := walkPagesTree(doc, kid, visited, depth+1, nodes); leaf != nil {
			return leaf
		}
	}
	return nil
}

func extractPageContentRefs(doc *pdfDocumentIndex, page *pdfObject) []pdfObjRef {
	if page == nil {
		return nil
	}
	return extractDictRefList(doc, page.dictBytes, "Contents")
}

func extractDictRefList(doc *pdfDocumentIndex, dict []byte, key string) []pdfObjRef {
	keyToken := []byte("/" + key)
	idx := 0
	for idx < len(dict) {
		pos := bytes.Index(dict[idx:], keyToken)
		if pos < 0 {
			return nil
		}
		after := idx + pos + len(keyToken)
		if after < len(dict) && !isPDFDelimiterOrSpace(dict[after]) {
			idx = after
			continue
		}
		p := skipPDFSpaces(dict, after)
		if p >= len(dict) {
			return nil
		}
		if dict[p] == '[' {
			end := bytes.IndexByte(dict[p:], ']')
			if end < 0 {
				return nil
			}
			return parseRefsFromSlice(dict[p+1 : p+end])
		}
		refs := parseRefsFromSlice(dict[p:])
		if len(refs) == 0 {
			return nil
		}
		firstRef := refs[0]
		if target, ok := doc.objects[firstRef]; ok && !target.hasStream {
			trimmed := bytes.TrimSpace(target.rawBody)
			if bytes.HasPrefix(trimmed, []byte("[")) {
				if end := bytes.IndexByte(trimmed, ']'); end > 0 {
					return parseRefsFromSlice(trimmed[1:end])
				}
			}
		}
		return []pdfObjRef{firstRef}
	}
	return nil
}

var pdfSingleRefRe = regexp.MustCompile(`(\d+)\s+(\d+)\s+R\b`)

func parseRefsFromSlice(b []byte) []pdfObjRef {
	matches := pdfSingleRefRe.FindAllSubmatch(b, -1)
	out := make([]pdfObjRef, 0, len(matches))
	for _, m := range matches {
		num, err1 := strconv.Atoi(string(m[1]))
		gen, err2 := strconv.Atoi(string(m[2]))
		if err1 == nil && err2 == nil && num > 0 && gen >= 0 {
			out = append(out, pdfObjRef{num: num, gen: gen})
		}
	}
	return out
}

func decodePDFStream(dictBytes, streamData []byte, budget *int) ([]byte, bool) {
	if *budget <= 0 || len(streamData) == 0 {
		return nil, false
	}

	filters := parsePDFFilterNames(dictBytes)
	cur := streamData
	if len(filters) == 0 {
		if len(cur) > *budget {
			cur = cur[:*budget]
		}
		*budget -= len(cur)
		return cur, true
	}

	for _, filter := range filters {
		switch filter {
		case "FlateDecode", "Fl":
			zr, err := zlib.NewReader(bytes.NewReader(cur))
			if err != nil {
				return nil, false
			}
			limit := int64(*budget)
			decoded, readErr := io.ReadAll(io.LimitReader(zr, limit+1))
			_ = zr.Close()
			if readErr != nil && len(decoded) == 0 {
				return nil, false
			}
			if int64(len(decoded)) > limit {
				decoded = decoded[:*budget]
			}
			*budget -= len(decoded)
			cur = decoded
		case "ASCII85Decode", "A85":
			cleaned := bytes.TrimSpace(cur)
			if endIdx := bytes.Index(cleaned, []byte("~>")); endIdx >= 0 {
				cleaned = cleaned[:endIdx]
			}
			dec := ascii85.NewDecoder(bytes.NewReader(cleaned))
			limit := int64(*budget)
			decoded, err := io.ReadAll(io.LimitReader(dec, limit+1))
			if err != nil && len(decoded) == 0 {
				return nil, false
			}
			if int64(len(decoded)) > limit {
				decoded = decoded[:*budget]
			}
			*budget -= len(decoded)
			cur = decoded
		case "ASCIIHexDecode", "AHx":
			var hexBuf []byte
			for _, b := range cur {
				if b == '>' {
					break
				}
				if !isPDFSpace(b) {
					hexBuf = append(hexBuf, b)
				}
			}
			if len(hexBuf)%2 == 1 {
				hexBuf = append(hexBuf, '0')
			}
			decoded := make([]byte, hex.DecodedLen(len(hexBuf)))
			nDec, err := hex.Decode(decoded, hexBuf)
			if err != nil {
				return nil, false
			}
			decoded = decoded[:nDec]
			if len(decoded) > *budget {
				decoded = decoded[:*budget]
			}
			*budget -= len(decoded)
			cur = decoded
		default:
			// Unsupported or image filter (DCTDecode, CCITTFaxDecode, etc.): skip safely.
			return nil, false
		}
		if *budget <= 0 {
			break
		}
	}
	return cur, true
}

func parsePDFFilterNames(dictBytes []byte) []string {
	m := pdfFilterKeyRe.FindSubmatch(dictBytes)
	if len(m) == 0 {
		return nil
	}
	if len(m[2]) > 0 {
		return []string{string(m[2])}
	}
	var names []string
	for _, part := range strings.Fields(string(m[1])) {
		for _, tok := range strings.Split(part, "/") {
			tok = strings.TrimSpace(tok)
			if tok != "" {
				names = append(names, tok)
			}
		}
	}
	return names
}

type pdfToUnicodeCMap struct {
	mapping map[uint32]string
}

type pdfFontCMaps struct {
	byFont   map[string]*pdfToUnicodeCMap
	fallback *pdfToUnicodeCMap
}

func (fc *pdfFontCMaps) lookup(fontName string) *pdfToUnicodeCMap {
	if fc == nil {
		return nil
	}
	key := strings.TrimPrefix(strings.TrimSpace(fontName), "/")
	return fc.byFont[key]
}

type pdfFontResourceEntry struct {
	name   string
	ref    pdfObjRef
	hasRef bool
	inline []byte
}

func extractPageFontCMaps(doc *pdfDocumentIndex, page *pdfObject, budget *int) *pdfFontCMaps {
	if page == nil || *budget <= 0 {
		return nil
	}
	// Look up Resources on the leaf /Page, or walk /Parent nodes if inherited.
	var resDict []byte
	cur := page
	visited := make(map[pdfObjRef]bool)
	for depth := 0; cur != nil && depth < maxPDFPageTreeDepth && !visited[cur.ref]; depth++ {
		visited[cur.ref] = true
		if rDict, ok := extractSubDict(cur.dictBytes, "Resources"); ok {
			resDict = rDict
			break
		}
		if rRef, ok := parseDictIndirectRef(cur.dictBytes, "Resources"); ok {
			if rObj := doc.objects[rRef]; rObj != nil {
				resDict = rObj.dictBytes
				if len(resDict) == 0 {
					resDict = rObj.rawBody
				}
				break
			}
		}
		parentRef, ok := parseDictIndirectRef(cur.dictBytes, "Parent")
		if !ok {
			break
		}
		cur = doc.objects[parentRef]
	}
	if len(resDict) == 0 {
		return nil
	}

	var fontDict []byte
	if fDict, ok := extractSubDict(resDict, "Font"); ok {
		fontDict = fDict
	} else if fRef, ok := parseDictIndirectRef(resDict, "Font"); ok {
		if fObj := doc.objects[fRef]; fObj != nil {
			fontDict = fObj.dictBytes
			if len(fontDict) == 0 {
				fontDict = fObj.rawBody
			}
		}
	}
	if len(fontDict) == 0 {
		return nil
	}

	entries := parseFontResourceEntries(fontDict)
	if len(entries) == 0 {
		return nil
	}

	out := &pdfFontCMaps{
		byFont: make(map[string]*pdfToUnicodeCMap, len(entries)),
	}
	decodedByObj := make(map[pdfObjRef]*pdfToUnicodeCMap)

	for _, ent := range entries {
		if *budget <= 0 {
			break
		}
		var fontBody []byte
		if ent.hasRef {
			fObj := doc.objects[ent.ref]
			if fObj == nil {
				continue
			}
			fontBody = fObj.dictBytes
			if len(fontBody) == 0 {
				fontBody = fObj.rawBody
			}
		} else {
			fontBody = ent.inline
		}
		toUniRef, ok := parseDictIndirectRef(fontBody, "ToUnicode")
		if !ok {
			continue
		}
		fontCMap, cached := decodedByObj[toUniRef]
		if !cached {
			tuObj := doc.objects[toUniRef]
			if tuObj == nil || !tuObj.hasStream {
				continue
			}
			plain, ok := decodePDFStream(tuObj.dictBytes, tuObj.streamData, budget)
			if !ok {
				continue
			}
			parsedMap := &pdfToUnicodeCMap{mapping: make(map[uint32]string)}
			parseCMapEntries(plain, parsedMap.mapping)
			if len(parsedMap.mapping) == 0 {
				continue
			}
			decodedByObj[toUniRef] = parsedMap
			fontCMap = parsedMap
		}
		out.byFont[ent.name] = fontCMap
		if out.fallback == nil {
			out.fallback = fontCMap
		}
	}
	if len(out.byFont) == 0 {
		return nil
	}
	return out
}

func parseFontResourceEntries(fontDict []byte) []pdfFontResourceEntry {
	n := len(fontDict)
	p := skipPDFSpacesAndComments(fontDict, 0)
	if p+1 < n && fontDict[p] == '<' && fontDict[p+1] == '<' {
		p += 2
	}

	var entries []pdfFontResourceEntry
	for p < n {
		p = skipPDFSpacesAndComments(fontDict, p)
		if p >= n || (p+1 < n && fontDict[p] == '>' && fontDict[p+1] == '>') {
			break
		}
		if fontDict[p] != '/' {
			p++
			continue
		}
		nameStart := p + 1
		p++
		for p < n && !isPDFDelimiterOrSpace(fontDict[p]) {
			p++
		}
		fontName := string(fontDict[nameStart:p])
		p = skipPDFSpacesAndComments(fontDict, p)
		if fontName == "" || p >= n {
			continue
		}
		if p+1 < n && fontDict[p] == '<' && fontDict[p+1] == '<' {
			if inlineDict, endPos, ok := extractFirstDict(fontDict, p); ok {
				entries = append(entries, pdfFontResourceEntry{name: fontName, inline: inlineDict})
				p = endPos
				continue
			}
		}
		if ref, nextPos, ok := parseSingleIndirectRefAt(fontDict, p); ok {
			entries = append(entries, pdfFontResourceEntry{name: fontName, ref: ref, hasRef: true})
			p = nextPos
			continue
		}
	}
	return entries
}

func parseSingleIndirectRefAt(data []byte, pos int) (pdfObjRef, int, bool) {
	n := len(data)
	p := skipPDFSpaces(data, pos)
	numStart := p
	for p < n && p-numStart < 10 && data[p] >= '0' && data[p] <= '9' {
		p++
	}
	if p == numStart || p >= n || !isPDFSpace(data[p]) {
		return pdfObjRef{}, pos, false
	}
	num, err := strconv.Atoi(string(data[numStart:p]))
	if err != nil || num <= 0 {
		return pdfObjRef{}, pos, false
	}
	p = skipPDFSpaces(data, p)
	genStart := p
	for p < n && p-genStart < 6 && data[p] >= '0' && data[p] <= '9' {
		p++
	}
	if p == genStart || p >= n || !isPDFSpace(data[p]) {
		return pdfObjRef{}, pos, false
	}
	gen, err := strconv.Atoi(string(data[genStart:p]))
	if err != nil || gen < 0 {
		return pdfObjRef{}, pos, false
	}
	p = skipPDFSpaces(data, p)
	if p >= n || data[p] != 'R' {
		return pdfObjRef{}, pos, false
	}
	after := p + 1
	if after < n && !isPDFDelimiterOrSpace(data[after]) {
		return pdfObjRef{}, pos, false
	}
	return pdfObjRef{num: num, gen: gen}, after, true
}

func extractSubDict(dict []byte, key string) ([]byte, bool) {
	keyToken := []byte("/" + key)
	idx := 0
	for idx < len(dict) {
		pos := bytes.Index(dict[idx:], keyToken)
		if pos < 0 {
			return nil, false
		}
		p := idx + pos + len(keyToken)
		if p < len(dict) && !isPDFDelimiterOrSpace(dict[p]) {
			idx = p
			continue
		}
		p = skipPDFSpaces(dict, p)
		if p+1 < len(dict) && dict[p] == '<' && dict[p+1] == '<' {
			sub, _, ok := extractFirstDict(dict, p)
			return sub, ok
		}
		idx = p
	}
	return nil, false
}

func parseCMapEntries(plain []byte, dst map[uint32]string) {
	s := string(plain)
	// Parse beginbfchar ... endbfchar pairs: <src> <dst>
	for {
		start := strings.Index(s, "beginbfchar")
		if start < 0 {
			break
		}
		rest := s[start+len("beginbfchar"):]
		end := strings.Index(rest, "endbfchar")
		if end < 0 {
			break
		}
		block := rest[:end]
		s = rest[end+len("endbfchar"):]

		hexs := extractAllHexStrings([]byte(block))
		for i := 0; i+1 < len(hexs); i += 2 {
			code := bytesToUint32(hexs[i])
			dst[code] = decodeUTF16BEText(hexs[i+1])
		}
	}

	// Parse beginbfrange ... endbfrange: <lo> <hi> <dstStart>
	s = string(plain)
	for {
		start := strings.Index(s, "beginbfrange")
		if start < 0 {
			break
		}
		rest := s[start+len("beginbfrange"):]
		end := strings.Index(rest, "endbfrange")
		if end < 0 {
			break
		}
		block := rest[:end]
		s = rest[end+len("endbfrange"):]

		hexs := extractAllHexStrings([]byte(block))
		for i := 0; i+2 < len(hexs); i += 3 {
			lo := bytesToUint32(hexs[i])
			hi := bytesToUint32(hexs[i+1])
			base := bytesToUint32(hexs[i+2])
			if hi < lo || hi-lo > 512 {
				continue
			}
			for c := lo; c <= hi; c++ {
				r := rune(base + (c - lo))
				dst[c] = string(r)
			}
		}
	}
}

func extractAllHexStrings(b []byte) [][]byte {
	var out [][]byte
	noCloseHexUntil := -1
	for i := 0; i < len(b); i++ {
		if b[i] == '<' && (i+1 >= len(b) || b[i+1] != '<') && i >= noCloseHexUntil {
			raw, scanned, ok := readPDFHexStringBounded(b[i:])
			if ok {
				out = append(out, raw)
				i += scanned - 1
				continue
			}
			if scanned > 0 {
				noCloseHexUntil = i + scanned
			}
		}
	}
	return out
}

func bytesToUint32(b []byte) uint32 {
	var v uint32
	for _, x := range b {
		v = (v << 8) | uint32(x)
	}
	return v
}

func decodeUTF16BEText(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if len(raw)%2 == 0 {
		u16 := make([]uint16, 0, len(raw)/2)
		for i := 0; i+1 < len(raw); i += 2 {
			u16 = append(u16, uint16(raw[i])<<8|uint16(raw[i+1]))
		}
		return string(utf16.Decode(u16))
	}
	return string(raw)
}

type contentOperand struct {
	kind  byte // 's' string, 'h' hex, 'a' array, 'n' number, 'N' name
	bytes []byte
	num   float64
	name  string
	array []contentOperand
}

type pdfContentTextState struct {
	activeCMap *pdfToUnicodeCMap
	tfSeen     bool
}

// extractTextFromPDFContentStream parses PDF text operators (Tj, TJ, ', ") and
// text positioning breaks (Td, TD, T*, Tm, ET) from a decoded content stream.
func extractTextFromPDFContentStream(stream []byte, fontCMaps *pdfFontCMaps) string {
	var state pdfContentTextState
	if fontCMaps != nil {
		state.activeCMap = fontCMaps.fallback
	}
	return extractTextFromPDFContentStreamWithState(stream, fontCMaps, &state)
}

func extractTextFromPDFContentStreamWithState(stream []byte, fontCMaps *pdfFontCMaps, state *pdfContentTextState) string {
	var out strings.Builder
	var stack []contentOperand

	emitSpace := func() {
		if out.Len() == 0 {
			return
		}
		s := out.String()
		last := s[len(s)-1]
		if last != ' ' && last != '\n' && last != '\t' {
			out.WriteByte(' ')
		}
	}

	currentCMap := func() *pdfToUnicodeCMap {
		if state != nil {
			return state.activeCMap
		}
		if fontCMaps != nil {
			return fontCMaps.fallback
		}
		return nil
	}

	decodeStr := func(op contentOperand) string {
		if op.kind == 'h' {
			return decodePDFContentHex(op.bytes, currentCMap())
		}
		return decodePDFContentBytes(op.bytes)
	}

	n := len(stream)
	i := 0
	noCloseDictUntil := -1
	noCloseHexUntil := -1
	noCloseArrayUntil := -1

	for i < n {
		b := stream[i]
		if isPDFSpace(b) {
			i++
			continue
		}
		if b == '%' {
			for i < n && stream[i] != '\n' && stream[i] != '\r' {
				i++
			}
			continue
		}
		if b == '(' {
			raw, consumed, terminated := readPDFLiteralStringBoundedMax(stream[i:], maxFirstPageUncompressedBytes)
			if terminated && consumed > 0 {
				stack = append(stack, contentOperand{kind: 's', bytes: raw})
				i += consumed
				continue
			}
			if !terminated && len(raw) > 0 {
				out.WriteString(decodePDFContentBytes(raw))
				i += consumed
				continue
			}
			i++
			continue
		}
		if b == '<' {
			if i+1 < n && stream[i+1] == '<' {
				// Inline dictionary in content stream (e.g. BDC properties): skip cleanly in O(N).
				if i >= noCloseDictUntil {
					_, endPos, ok, noClose := extractFirstDictBounded(stream, i)
					if noClose > noCloseDictUntil {
						noCloseDictUntil = noClose
					}
					if ok {
						i = endPos
						continue
					}
				}
				i += 2
				continue
			}
			if i >= noCloseHexUntil {
				raw, scanned, ok := readPDFHexStringBounded(stream[i:])
				if ok {
					stack = append(stack, contentOperand{kind: 'h', bytes: raw})
					i += scanned
					continue
				}
				if scanned > 0 {
					noCloseHexUntil = i + scanned
				}
			}
			i++
			continue
		}
		if b == '[' {
			if i >= noCloseArrayUntil {
				arr, consumed, terminated, noCloseArr := parseContentArrayBounded(stream[i:])
				if !terminated && noCloseArr > 0 && i+noCloseArr > noCloseArrayUntil {
					noCloseArrayUntil = i + noCloseArr
				}
				if terminated && consumed > 0 {
					stack = append(stack, contentOperand{kind: 'a', array: arr})
					i += consumed
					continue
				}
				if !terminated && len(arr) > 0 {
					stack = append(stack, contentOperand{kind: 'a', array: arr})
					i += consumed
					continue
				}
			}
			i++
			continue
		}
		if b == '/' {
			// Retain /FontName tokens so Tf switches the active font's ToUnicode CMap.
			j := i + 1
			for j < n && !isPDFDelimiterOrSpace(stream[j]) {
				j++
			}
			stack = append(stack, contentOperand{kind: 'N', name: string(stream[i+1 : j])})
			i = j
			continue
		}
		if (b >= '0' && b <= '9') || b == '-' || b == '+' || b == '.' {
			j := i + 1
			for j < n && ((stream[j] >= '0' && stream[j] <= '9') || stream[j] == '.') {
				j++
			}
			if val, err := strconv.ParseFloat(string(stream[i:j]), 64); err == nil {
				stack = append(stack, contentOperand{kind: 'n', num: val})
			}
			i = j
			continue
		}

		// Operator keyword.
		j := i
		for j < n && !isPDFDelimiterOrSpace(stream[j]) {
			j++
		}
		op := string(stream[i:j])
		i = j

		switch op {
		case "Tf":
			if state != nil {
				for k := len(stack) - 1; k >= 0; k-- {
					if stack[k].kind == 'N' {
						state.tfSeen = true
						state.activeCMap = fontCMaps.lookup(stack[k].name)
						break
					}
				}
			}
			stack = stack[:0]
		case "Tj":
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				if top.kind == 's' || top.kind == 'h' {
					txt := decodeStr(top)
					if txt != "" {
						out.WriteString(txt)
					}
				}
			}
			stack = stack[:0]
		case "TJ":
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				if top.kind == 'a' {
					for _, elem := range top.array {
						switch elem.kind {
						case 's', 'h':
							out.WriteString(decodeStr(elem))
						case 'n':
							if elem.num <= -100 {
								emitSpace()
							}
						}
					}
				}
			}
			stack = stack[:0]
		case "'", "\"":
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				if top.kind == 's' || top.kind == 'h' {
					emitSpace()
					out.WriteString(decodeStr(top))
				}
			}
			stack = stack[:0]
		case "Td", "TD", "T*", "Tm", "ET":
			emitSpace()
			stack = stack[:0]
		default:
			stack = stack[:0]
		}
	}

	return cleanReadablePDFText(out.String())
}

func parseContentArrayBounded(s []byte) (elems []contentOperand, consumed int, terminated bool, noCloseHorizon int) {
	if len(s) == 0 || s[0] != '[' {
		return nil, 0, false, 0
	}
	limit := len(s)
	if limit > maxPDFArrayBytes {
		limit = maxPDFArrayBytes
	}
	i := 1
	noCloseHexUntil := -1
	for i < limit {
		b := s[i]
		if isPDFSpace(b) {
			i++
			continue
		}
		if b == ']' {
			return elems, i + 1, true, 0
		}
		if b == '(' {
			raw, litConsumed, litTerm := readPDFLiteralStringBoundedMax(s[i:limit], maxPDFLiteralBytes)
			if litTerm && litConsumed > 0 {
				elems = append(elems, contentOperand{kind: 's', bytes: raw})
				i += litConsumed
				continue
			}
			if !litTerm && litConsumed > 0 {
				if len(raw) > 0 {
					elems = append(elems, contentOperand{kind: 's', bytes: raw})
				}
				i += litConsumed
				continue
			}
		}
		if b == '<' && (i+1 >= limit || s[i+1] != '<') && i >= noCloseHexUntil {
			raw, hexScanned, ok := readPDFHexStringBounded(s[i:limit])
			if ok {
				elems = append(elems, contentOperand{kind: 'h', bytes: raw})
				i += hexScanned
				continue
			}
			if hexScanned > 0 {
				noCloseHexUntil = i + hexScanned
			}
		}
		if (b >= '0' && b <= '9') || b == '-' || b == '+' || b == '.' {
			j := i + 1
			for j < limit && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.') {
				j++
			}
			if val, err := strconv.ParseFloat(string(s[i:j]), 64); err == nil {
				elems = append(elems, contentOperand{kind: 'n', num: val})
			}
			i = j
			continue
		}
		i++
	}
	return elems, limit, false, limit
}

func decodePDFContentBytes(raw []byte) string {
	decoded := decodePDFBytesToUTF8(raw)
	if utf8.ValidString(decoded) {
		return decoded
	}
	// Fallback Latin-1/PDFDocEncoding byte-to-rune conversion.
	var sb strings.Builder
	for _, b := range raw {
		if b >= 0x20 {
			sb.WriteRune(rune(b))
		} else if b == '\n' || b == '\r' || b == '\t' {
			sb.WriteByte(' ')
		}
	}
	return sb.String()
}

func decodePDFContentHex(raw []byte, toUnicode *pdfToUnicodeCMap) string {
	if len(raw) == 0 {
		return ""
	}
	if len(raw) >= 2 && ((raw[0] == 0xFE && raw[1] == 0xFF) || (raw[0] == 0xFF && raw[1] == 0xFE)) {
		return decodePDFBytesToUTF8(raw)
	}
	if toUnicode != nil && len(toUnicode.mapping) > 0 {
		var sb strings.Builder
		if len(raw)%2 == 0 {
			mappedAll := true
			for i := 0; i+1 < len(raw); i += 2 {
				code := uint32(raw[i])<<8 | uint32(raw[i+1])
				if s, ok := toUnicode.mapping[code]; ok {
					sb.WriteString(s)
				} else {
					mappedAll = false
					break
				}
			}
			if mappedAll && sb.Len() > 0 {
				return sb.String()
			}
			sb.Reset()
		}
		for _, b := range raw {
			if s, ok := toUnicode.mapping[uint32(b)]; ok {
				sb.WriteString(s)
			}
		}
		if sb.Len() > 0 {
			return sb.String()
		}
	}

	// Heuristic: 2-byte UTF-16BE ASCII glyphs without BOM (e.g. <00480065006C006C006F>).
	if len(raw)%2 == 0 && len(raw) >= 4 {
		zeroEven := 0
		printableOdd := 0
		pairs := len(raw) / 2
		for i := 0; i+1 < len(raw); i += 2 {
			if raw[i] == 0x00 {
				zeroEven++
			}
			if raw[i+1] >= 0x20 && raw[i+1] <= 0x7E {
				printableOdd++
			}
		}
		if zeroEven*2 >= pairs && printableOdd*2 >= pairs {
			return decodeUTF16BEText(raw)
		}
	}

	return decodePDFContentBytes(raw)
}

func cleanReadablePDFText(raw string) string {
	var sb strings.Builder
	for _, r := range raw {
		if r == '\x00' {
			continue
		}
		if unicode.IsControl(r) && r != ' ' && r != '\t' && r != '\n' && r != '\r' {
			sb.WriteByte(' ')
			continue
		}
		sb.WriteRune(r)
	}
	return strings.Join(strings.Fields(sb.String()), " ")
}

func readPDFLiteralStringWithLen(s []byte) ([]byte, int) {
	raw, consumed, ok := readPDFLiteralStringBoundedMax(s, maxPDFLiteralBytes)
	if !ok {
		return nil, 0
	}
	return raw, consumed
}

func readPDFLiteralStringBoundedMax(s []byte, maxBytes int) ([]byte, int, bool) {
	if len(s) == 0 || s[0] != '(' {
		return nil, 0, false
	}
	limit := len(s)
	if maxBytes > 0 && limit > maxBytes {
		limit = maxBytes
	}
	var out []byte
	depth := 1
	for i := 1; i < limit; i++ {
		b := s[i]
		if b == '\\' {
			if i+1 >= limit {
				break
			}
			next := s[i+1]
			switch next {
			case 'n':
				out = append(out, '\n')
				i++
			case 'r':
				out = append(out, '\r')
				i++
			case 't':
				out = append(out, '\t')
				i++
			case 'b':
				out = append(out, '\b')
				i++
			case 'f':
				out = append(out, '\f')
				i++
			case '(', ')', '\\':
				out = append(out, next)
				i++
			case '\r':
				i++
				if i+1 < limit && s[i+1] == '\n' {
					i++
				}
			case '\n':
				i++
			default:
				if next >= '0' && next <= '7' {
					oct := int(next - '0')
					consumed := 1
					for consumed < 3 && i+1+consumed < limit {
						d := s[i+1+consumed]
						if d < '0' || d > '7' {
							break
						}
						oct = oct*8 + int(d-'0')
						consumed++
					}
					out = append(out, byte(oct))
					i += consumed
				} else {
					out = append(out, next)
					i++
				}
			}
			continue
		}
		if b == '(' {
			depth++
			out = append(out, b)
			continue
		}
		if b == ')' {
			depth--
			if depth == 0 {
				return out, i + 1, true
			}
			out = append(out, b)
			continue
		}
		out = append(out, b)
	}
	return out, limit, false
}

func isPDFSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' || b == 0x00
}

func isPDFLineOrSpace(b byte) bool {
	return isPDFSpace(b) || b == '>' || b == ']' || b == ')'
}

func isPDFDelimiterOrSpace(b byte) bool {
	if isPDFSpace(b) {
		return true
	}
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func skipPDFSpaces(data []byte, pos int) int {
	for pos < len(data) && isPDFSpace(data[pos]) {
		pos++
	}
	return pos
}

func skipPDFSpacesAndComments(data []byte, pos int) int {
	for pos < len(data) {
		if isPDFSpace(data[pos]) {
			pos++
			continue
		}
		if data[pos] == '%' {
			for pos < len(data) && data[pos] != '\n' && data[pos] != '\r' {
				pos++
			}
			continue
		}
		break
	}
	return pos
}
