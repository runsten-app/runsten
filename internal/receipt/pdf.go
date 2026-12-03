package receipt

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// maxTotalPDFInflate caps the cumulative decompressed bytes read across all streams of a
// single PDF, preventing multi-stream zlib decompression bombs.
const maxTotalPDFInflate = 64 << 20

// ReadPDF extracts an embedded Factur-X / ZUGFeRD 2.x (EN 16931 CII XML) invoice from a
// PDF/A-3 file and parses it with ReadCII. Plain PDFs without an embedded CII XML
// invoice, and encrypted PDFs, return a *FormatError.
func ReadPDF(file string, r io.Reader) (Result, error) {
	xmlData, err := extractFacturXXML(file, r)
	if err != nil {
		return Result{}, err
	}
	return ReadCII(file, bytes.NewReader(xmlData))
}

type pdfObjRef struct {
	num int
	gen int
}

type pdfStreamObj struct {
	ref          pdfObjRef
	streamStart  int
	raw          []byte
	lengthDirect int64
	lengthRef    pdfObjRef
	hasLenDirect bool
	hasLenRef    bool
	objType      string
	subtype      string
	filters      []string
	hasPredictor bool
}

func extractFacturXXML(file string, r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxPDFBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read receipt PDF: %w", err)
	}
	if len(data) == 0 {
		return nil, &FormatError{Reason: prefix(file, "file is empty")}
	}
	if len(data) > MaxPDFBytes {
		return nil, &FormatError{Reason: prefix(file, fmt.Sprintf("PDF exceeds %d MiB", MaxPDFBytes>>20))}
	}

	head := data
	if len(head) > 1024 {
		head = head[:1024]
	}
	if !bytes.Contains(head, []byte("%PDF-")) {
		return nil, &FormatError{Reason: prefix(file, "not a PDF file")}
	}

	streams, intObjs, filespecs, encrypted, err := scanPDFObjects(data)
	if err != nil {
		return nil, &FormatError{Reason: prefix(file, err.Error())}
	}
	if encrypted {
		return nil, &FormatError{Reason: prefix(file, "encrypted PDF is not supported")}
	}

	// Deduplicate streams by object reference, keeping the last definition in file order
	// so incremental PDF updates supersede earlier revisions.
	lastIdx := make(map[pdfObjRef]int, len(streams))
	for i, s := range streams {
		lastIdx[s.ref] = i
	}

	type candidate struct {
		stream     pdfStreamObj
		raw        []byte
		isEmbedded bool
		priority   int
		order      int
	}
	var candidates []candidate
	for i, s := range streams {
		if lastIdx[s.ref] != i || shouldSkipStream(s) {
			continue
		}
		raw := s.raw
		if s.hasLenRef {
			if resolvedLen, ok := intObjs[s.lengthRef]; ok && resolvedLen >= 0 {
				if exact, ok := sliceStreamByLength(data, s.streamStart, resolvedLen); ok {
					raw = exact
				}
			}
		}
		isEmbedded := s.objType == "EmbeddedFile" || filespecs[s.ref] != ""
		priority := 1
		if isEmbedded {
			priority = 2
		}
		if isFacturXFilename(filespecs[s.ref]) {
			priority = 3
		}
		candidates = append(candidates, candidate{stream: s, raw: raw, isEmbedded: isEmbedded, priority: priority, order: i})
	}
	// Best first: the Factur-X file name, then any embedded file, then other streams; within
	// a priority, later objects first (incremental updates). The first CII invoice wins, so
	// a regular Factur-X PDF never inflates its page content or fonts.
	sort.SliceStable(candidates, func(a, b int) bool {
		if candidates[a].priority != candidates[b].priority {
			return candidates[a].priority > candidates[b].priority
		}
		return candidates[a].order > candidates[b].order
	})

	var totalInflated int64
	var oversizedErr error
	for _, c := range candidates {
		payload, oversized, skip, err := decodeStreamPayload(file, c.raw, c.stream.filters, c.isEmbedded, &totalInflated)
		if err != nil {
			return nil, err
		}
		if oversized != nil {
			if oversizedErr == nil {
				oversizedErr = oversized
			}
			continue
		}
		if skip {
			continue
		}
		rootLocal, rootSpace, err := sniffXMLRoot(trimXMLStart(payload))
		if err != nil {
			continue
		}
		if rootLocal != "CrossIndustryInvoice" || (rootSpace != "" && !strings.HasPrefix(rootSpace, ciiNamespacePrefix)) {
			continue
		}
		return payload, nil
	}

	if oversizedErr != nil {
		return nil, oversizedErr
	}
	return nil, &FormatError{Reason: prefix(file, "PDF does not contain an embedded Factur-X/ZUGFeRD XML invoice; convert plain PDFs to Runsten CSV")}
}

func shouldSkipStream(s pdfStreamObj) bool {
	switch s.objType {
	case "XRef", "ObjStm", "Metadata":
		return true
	}
	switch s.subtype {
	case "Image", "Form", "Type1C", "CIDFontType0C", "OpenType":
		return true
	}
	if s.hasPredictor {
		return true
	}
	if len(s.filters) == 0 {
		return false
	}
	return len(s.filters) != 1 || s.filters[0] != "FlateDecode"
}

// xmlPeekBytes is how much of a stream is decoded to decide whether it may hold XML
// before it is decoded in full.
const xmlPeekBytes = 1024

// decodeStreamPayload returns a stream's decoded bytes when they may be an XML document,
// an oversized error when an embedded/XML-looking stream exceeds MaxXMLBytes (so callers
// can still inspect remaining candidates), or skip for non-XML / corrupt streams. Only
// the first xmlPeekBytes of a FlateDecode stream are inflated to decide; every inflated
// byte counts toward maxTotalPDFInflate.
func decodeStreamPayload(file string, raw []byte, filters []string, isEmbedded bool, totalInflated *int64) (payload []byte, oversized error, skip bool, err error) {
	tooLarge := &FormatError{Reason: prefix(file, fmt.Sprintf("embedded XML exceeds %d MiB", MaxXMLBytes>>20))}

	if len(filters) == 0 {
		if !startsLikeXML(raw[:min(len(raw), xmlPeekBytes)]) {
			return nil, nil, true, nil
		}
		if len(raw) > MaxXMLBytes {
			if isEmbedded || looksLikeXML(raw[:min(len(raw), 512)]) {
				return nil, tooLarge, false, nil
			}
			return nil, nil, true, nil
		}
		return raw, nil, false, nil
	}

	zr, zerr := zlib.NewReader(bytes.NewReader(raw))
	if zerr != nil {
		return nil, nil, true, nil //nolint:nilerr // a corrupt stream is skipped, not an error
	}
	defer func() { _ = zr.Close() }()

	head, headErr := io.ReadAll(io.LimitReader(zr, xmlPeekBytes))
	*totalInflated += int64(len(head))
	if *totalInflated > maxTotalPDFInflate {
		return nil, nil, false, &FormatError{Reason: prefix(file, "PDF streams exceed decompression limit")}
	}
	if !startsLikeXML(head) {
		return nil, nil, true, nil
	}
	if headErr != nil {
		return nil, nil, true, nil
	}
	if len(head) < xmlPeekBytes {
		return head, nil, false, nil
	}

	rest, restErr := io.ReadAll(io.LimitReader(zr, MaxXMLBytes+1-int64(len(head))))
	*totalInflated += int64(len(rest))
	if *totalInflated > maxTotalPDFInflate {
		return nil, nil, false, &FormatError{Reason: prefix(file, "PDF streams exceed decompression limit")}
	}
	out := make([]byte, 0, len(head)+len(rest))
	out = append(out, head...)
	out = append(out, rest...)
	if len(out) > MaxXMLBytes {
		if isEmbedded || looksLikeXML(out[:min(len(out), 512)]) {
			return nil, tooLarge, false, nil
		}
		return nil, nil, true, nil
	}
	if restErr != nil {
		return nil, nil, true, nil
	}
	return out, nil, false, nil
}

// trimXMLStart drops a UTF-8 byte order mark and leading whitespace.
func trimXMLStart(b []byte) []byte {
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	return bytes.TrimLeft(b, " \t\r\n")
}

// startsLikeXML reports whether b, past a byte order mark and whitespace, opens a tag.
func startsLikeXML(b []byte) bool {
	b = trimXMLStart(b)
	return len(b) > 0 && b[0] == '<'
}

func looksLikeXML(b []byte) bool {
	b = trimXMLStart(b)
	return bytes.HasPrefix(b, []byte("<?xml")) || bytes.Contains(b, []byte("CrossIndustryInvoice"))
}

func isFacturXFilename(name string) bool {
	if name == "" {
		return false
	}
	// Strip any path prefix just in case.
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "factur-x.xml", "zugferd-invoice.xml", "xrechnung.xml":
		return true
	}
	return false
}

// scanPDFObjects walks top-level indirect objects and trailers in a PDF byte slice.
// By advancing past each stream's payload, binary stream bytes are never mistaken for
// PDF object headers, dictionaries, or /Encrypt entries.
func scanPDFObjects(data []byte) (streams []pdfStreamObj, intObjs map[pdfObjRef]int64, filespecs map[pdfObjRef]string, encrypted bool, err error) {
	intObjs = make(map[pdfObjRef]int64)
	filespecs = make(map[pdfObjRef]string)

	n := len(data)
	pos := 0
	for pos < n {
		pos = skipPDFWhitespaceAndComments(data, pos)
		if pos >= n {
			break
		}

		// Check for a trailer dictionary (may carry /Encrypt).
		if hasKeywordAt(data, pos, "trailer") {
			p := skipPDFWhitespaceAndComments(data, pos+len("trailer"))
			if p+1 < n && data[p] == '<' && data[p+1] == '<' {
				dictEnd := findDictEnd(data, p)
				if dictEnd < 0 {
					return nil, nil, nil, false, errors.New("malformed PDF: unterminated trailer dictionary")
				}
				enc, err := dictHasEncrypt(data[p+2 : dictEnd-2])
				if err != nil {
					return nil, nil, nil, false, err
				}
				if enc {
					encrypted = true
				}
				pos = dictEnd
				continue
			}
			pos += len("trailer")
			continue
		}

		// Try to match an indirect object header: <num> <gen> obj
		if ref, afterHeader, ok := parseObjHeader(data, pos); ok {
			bodyStart := skipPDFWhitespaceAndComments(data, afterHeader)
			if bodyStart >= n {
				break
			}

			// Dictionary (possibly followed by a stream).
			if bodyStart+1 < n && data[bodyStart] == '<' && data[bodyStart+1] == '<' {
				dictEnd := findDictEnd(data, bodyStart)
				if dictEnd < 0 {
					return nil, nil, nil, false, errors.New("malformed PDF: unterminated dictionary")
				}
				dictInner := data[bodyStart+2 : dictEnd-2]
				meta, err := parseStreamDict(dictInner)
				if err != nil {
					return nil, nil, nil, false, err
				}
				if meta.hasEncrypt {
					encrypted = true
				}
				if meta.filespecName != "" && len(meta.filespecRefs) > 0 {
					for _, efRef := range meta.filespecRefs {
						filespecs[efRef] = meta.filespecName
					}
				}

				afterDict := skipPDFWhitespaceAndComments(data, dictEnd)
				if hasKeywordAt(data, afterDict, "stream") {
					streamStart := afterDict + len("stream")
					if streamStart < n && data[streamStart] == '\r' {
						streamStart++
					}
					if streamStart < n && data[streamStart] == '\n' {
						streamStart++
					}
					raw, afterEndstream := extractStreamBytes(data, streamStart, meta.hasLenDirect, meta.lengthDirect)
					streams = append(streams, pdfStreamObj{
						ref:          ref,
						streamStart:  streamStart,
						raw:          raw,
						lengthDirect: meta.lengthDirect,
						lengthRef:    meta.lengthRef,
						hasLenDirect: meta.hasLenDirect,
						hasLenRef:    meta.hasLenRef,
						objType:      meta.objType,
						subtype:      meta.subtype,
						filters:      meta.filters,
						hasPredictor: meta.hasPredictor,
					})
					pos = afterEndstream
					continue
				}
				pos = dictEnd
				continue
			}

			// Indirect integer object (e.g. `13 0 obj 1234 endobj`) used for `/Length 13 0 R`.
			if val, endPos, ok := parseIndirectInt(data, bodyStart); ok {
				intObjs[ref] = val
				pos = endPos
				continue
			}

			pos = afterHeader
			continue
		}

		// Advance to the next whitespace/delimiter boundary so we scan in O(n).
		pos = advancePDFToken(data, pos)
	}

	return streams, intObjs, filespecs, encrypted, nil
}

func isPDFWhitespace(b byte) bool {
	switch b {
	case 0, '\t', '\n', '\f', '\r', ' ':
		return true
	}
	return false
}

func isPDFDelimiter(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func isPDFBoundary(b byte) bool {
	return isPDFWhitespace(b) || isPDFDelimiter(b)
}

func skipPDFWhitespaceAndComments(data []byte, pos int) int {
	n := len(data)
	for pos < n {
		if isPDFWhitespace(data[pos]) {
			pos++
			continue
		}
		if data[pos] == '%' {
			for pos < n && data[pos] != '\n' && data[pos] != '\r' {
				pos++
			}
			continue
		}
		break
	}
	return pos
}

func hasKeywordAt(data []byte, pos int, kw string) bool {
	if pos < 0 || pos+len(kw) > len(data) {
		return false
	}
	if pos > 0 && !isPDFBoundary(data[pos-1]) {
		return false
	}
	if string(data[pos:pos+len(kw)]) != kw {
		return false
	}
	end := pos + len(kw)
	return end == len(data) || isPDFBoundary(data[end])
}

func parseObjHeader(data []byte, pos int) (pdfObjRef, int, bool) {
	if pos > 0 && !isPDFBoundary(data[pos-1]) {
		return pdfObjRef{}, 0, false
	}
	num, p, ok := readNonNegInt(data, pos)
	if !ok || p >= len(data) || !isPDFWhitespace(data[p]) {
		return pdfObjRef{}, 0, false
	}
	p = skipPDFWhitespaceAndComments(data, p)
	gen, p, ok := readNonNegInt(data, p)
	if !ok || p >= len(data) || !isPDFWhitespace(data[p]) {
		return pdfObjRef{}, 0, false
	}
	p = skipPDFWhitespaceAndComments(data, p)
	if !hasKeywordAt(data, p, "obj") {
		return pdfObjRef{}, 0, false
	}
	return pdfObjRef{num: int(num), gen: int(gen)}, p + len("obj"), true
}

func parseIndirectInt(data []byte, pos int) (int64, int, bool) {
	val, p, ok := readNonNegInt(data, pos)
	if !ok {
		return 0, 0, false
	}
	p = skipPDFWhitespaceAndComments(data, p)
	if !hasKeywordAt(data, p, "endobj") {
		return 0, 0, false
	}
	return val, p + len("endobj"), true
}

func readNonNegInt(data []byte, pos int) (int64, int, bool) {
	start := pos
	for pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
		pos++
	}
	if pos == start || pos-start > 15 {
		return 0, start, false
	}
	if pos < len(data) && !isPDFBoundary(data[pos]) {
		return 0, start, false
	}
	v, err := strconv.ParseInt(string(data[start:pos]), 10, 64)
	if err != nil {
		return 0, start, false
	}
	return v, pos, true
}

func advancePDFToken(data []byte, pos int) int {
	n := len(data)
	if pos >= n {
		return n
	}
	switch data[pos] {
	case '(':
		return skipLiteralString(data, pos)
	case '<':
		if pos+1 < n && data[pos+1] == '<' {
			return pos + 2
		}
		return skipHexString(data, pos)
	case '%':
		for pos < n && data[pos] != '\n' && data[pos] != '\r' {
			pos++
		}
		return pos
	default:
		if isPDFDelimiter(data[pos]) {
			return pos + 1
		}
		for pos < n && !isPDFBoundary(data[pos]) {
			pos++
		}
		return pos
	}
}

func skipLiteralString(data []byte, pos int) int {
	n := len(data)
	depth := 0
	for pos < n {
		switch data[pos] {
		case '\\':
			pos += 2
			continue
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return pos + 1
			}
		}
		pos++
	}
	return n
}

func skipHexString(data []byte, pos int) int {
	n := len(data)
	pos++ // skip '<'
	for pos < n && data[pos] != '>' {
		pos++
	}
	if pos < n {
		pos++
	}
	return pos
}

// findDictEnd returns the byte index immediately after the closing ">>" matching the
// opening "<<" at start, or -1 if unbalanced.
func findDictEnd(data []byte, start int) int {
	n := len(data)
	if start+1 >= n || data[start] != '<' || data[start+1] != '<' {
		return -1
	}
	depth := 1
	pos := start + 2
	for pos < n {
		switch data[pos] {
		case '(':
			pos = skipLiteralString(data, pos)
		case '%':
			for pos < n && data[pos] != '\n' && data[pos] != '\r' {
				pos++
			}
		case '<':
			if pos+1 < n && data[pos+1] == '<' {
				depth++
				pos += 2
			} else {
				pos = skipHexString(data, pos)
			}
		case '>':
			if pos+1 < n && data[pos+1] == '>' {
				depth--
				pos += 2
				if depth == 0 {
					return pos
				}
			} else {
				pos++
			}
		default:
			pos++
		}
	}
	return -1
}

func sliceStreamByLength(data []byte, streamStart int, length int64) ([]byte, bool) {
	if length < 0 || int64(streamStart)+length > int64(len(data)) {
		return nil, false
	}
	end := streamStart + int(length)
	p := end
	for p < len(data) && (data[p] == '\r' || data[p] == '\n' || data[p] == ' ' || data[p] == '\t') {
		p++
	}
	if hasKeywordAt(data, p, "endstream") {
		return data[streamStart:end], true
	}
	return nil, false
}

func extractStreamBytes(data []byte, streamStart int, hasLen bool, length int64) ([]byte, int) {
	if hasLen && length >= 0 {
		if raw, ok := sliceStreamByLength(data, streamStart, length); ok {
			p := streamStart + int(length)
			for p < len(data) && (data[p] == '\r' || data[p] == '\n' || data[p] == ' ' || data[p] == '\t') {
				p++
			}
			return raw, p + len("endstream")
		}
	}
	// Fallback: search for the next `endstream` marker.
	idx := bytes.Index(data[streamStart:], []byte("endstream"))
	if idx < 0 {
		return data[streamStart:], len(data)
	}
	end := streamStart + idx
	// Strip one optional EOL immediately preceding `endstream` (ISO 32000-1 §7.3.8.1).
	if end > streamStart && data[end-1] == '\n' {
		end--
		if end > streamStart && data[end-1] == '\r' {
			end--
		}
	} else if end > streamStart && data[end-1] == '\r' {
		end--
	}
	return data[streamStart:end], streamStart + idx + len("endstream")
}

type pdfDictMeta struct {
	objType      string
	subtype      string
	filters      []string
	hasPredictor bool
	lengthDirect int64
	lengthRef    pdfObjRef
	hasLenDirect bool
	hasLenRef    bool
	hasEncrypt   bool
	filespecName string
	filespecRefs []pdfObjRef
}

func dictHasEncrypt(inner []byte) (bool, error) {
	m, err := parseStreamDict(inner)
	if err != nil {
		return false, err
	}
	return m.hasEncrypt, nil
}

func parseStreamDict(inner []byte) (pdfDictMeta, error) {
	var m pdfDictMeta
	var ufName, fName string
	var err error

	n := len(inner)
	pos := 0
	for pos < n {
		pos = skipPDFWhitespaceAndComments(inner, pos)
		if pos >= n {
			break
		}
		if inner[pos] != '/' {
			pos, err = skipPDFValue(inner, pos)
			if err != nil {
				return pdfDictMeta{}, err
			}
			continue
		}
		key, next := readPDFName(inner, pos)
		pos = skipPDFWhitespaceAndComments(inner, next)
		if pos >= n {
			break
		}

		switch key {
		case "Type":
			if inner[pos] == '/' {
				m.objType, pos = readPDFName(inner, pos)
			} else if pos, err = skipPDFValue(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
		case "Subtype":
			if inner[pos] == '/' {
				m.subtype, pos = readPDFName(inner, pos)
			} else if pos, err = skipPDFValue(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
		case "Filter":
			if m.filters, pos, err = readPDFFilterList(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
		case "DecodeParms":
			valStart := pos
			if pos, err = skipPDFValue(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
			if dictHasPredictor(inner[valStart:pos]) {
				m.hasPredictor = true
			}
		case "Length":
			if ref, endPos, ok := readPDFObjRef(inner, pos); ok {
				m.lengthRef = ref
				m.hasLenRef = true
				pos = endPos
			} else if v, endPos, ok := readNonNegInt(inner, pos); ok {
				m.lengthDirect = v
				m.hasLenDirect = true
				pos = endPos
			} else if pos, err = skipPDFValue(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
		case "Encrypt":
			m.hasEncrypt = true
			if pos, err = skipPDFValue(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
		case "UF":
			if s, endPos, ok := readPDFString(inner, pos); ok {
				ufName = s
				pos = endPos
			} else if pos, err = skipPDFValue(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
		case "F":
			if s, endPos, ok := readPDFString(inner, pos); ok {
				fName = s
				pos = endPos
			} else if pos, err = skipPDFValue(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
		case "EF":
			if pos+1 < n && inner[pos] == '<' && inner[pos+1] == '<' {
				end := findDictEnd(inner, pos)
				if end < 0 {
					return pdfDictMeta{}, errors.New("malformed PDF: unterminated dictionary")
				}
				if m.filespecRefs, err = parseEFRefs(inner[pos+2 : end-2]); err != nil {
					return pdfDictMeta{}, err
				}
				pos = end
				continue
			}
			if pos, err = skipPDFValue(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
		default:
			if pos, err = skipPDFValue(inner, pos); err != nil {
				return pdfDictMeta{}, err
			}
		}
	}

	if ufName != "" {
		m.filespecName = ufName
	} else {
		m.filespecName = fName
	}
	return m, nil
}

func readPDFName(data []byte, pos int) (string, int) {
	pos++ // skip '/'
	start := pos
	for pos < len(data) && !isPDFBoundary(data[pos]) {
		pos++
	}
	raw := data[start:pos]
	if bytes.IndexByte(raw, '#') < 0 {
		return string(raw), pos
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '#' && i+2 < len(raw) {
			if hi, ok1 := fromHexDigit(raw[i+1]); ok1 {
				if lo, ok2 := fromHexDigit(raw[i+2]); ok2 {
					if decoded := hi<<4 | lo; decoded != 0 {
						out = append(out, decoded)
						i += 2
						continue
					}
				}
			}
		}
		out = append(out, raw[i])
	}
	return string(out), pos
}

func fromHexDigit(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func readPDFObjRef(data []byte, pos int) (pdfObjRef, int, bool) {
	num, p, ok := readNonNegInt(data, pos)
	if !ok || p >= len(data) || !isPDFWhitespace(data[p]) {
		return pdfObjRef{}, pos, false
	}
	p = skipPDFWhitespaceAndComments(data, p)
	gen, p, ok := readNonNegInt(data, p)
	if !ok || p >= len(data) || !isPDFWhitespace(data[p]) {
		return pdfObjRef{}, pos, false
	}
	p = skipPDFWhitespaceAndComments(data, p)
	if !hasKeywordAt(data, p, "R") {
		return pdfObjRef{}, pos, false
	}
	return pdfObjRef{num: int(num), gen: int(gen)}, p + 1, true
}

func readPDFFilterList(data []byte, pos int) ([]string, int, error) {
	if pos < len(data) && data[pos] == '/' {
		name, next := readPDFName(data, pos)
		return []string{name}, next, nil
	}
	if pos < len(data) && data[pos] == '[' {
		pos++
		var list []string
		for pos < len(data) {
			pos = skipPDFWhitespaceAndComments(data, pos)
			if pos >= len(data) {
				break
			}
			if data[pos] == ']' {
				return list, pos + 1, nil
			}
			if data[pos] == '/' {
				var name string
				name, pos = readPDFName(data, pos)
				list = append(list, name)
			} else {
				var err error
				if pos, err = skipPDFValue(data, pos); err != nil {
					return nil, pos, err
				}
			}
		}
		return list, pos, nil
	}
	next, err := skipPDFValue(data, pos)
	return nil, next, err
}

func dictHasPredictor(val []byte) bool {
	val = bytes.TrimSpace(val)
	if len(val) < 4 {
		return false
	}
	// Handle both single dict `<< /Predictor 12 >>` and array `[ << /Predictor 12 >> ]`.
	idx := bytes.Index(val, []byte("/Predictor"))
	if idx < 0 {
		return false
	}
	p := skipPDFWhitespaceAndComments(val, idx+len("/Predictor"))
	v, _, ok := readNonNegInt(val, p)
	return ok && v > 1
}

func parseEFRefs(inner []byte) ([]pdfObjRef, error) {
	var refs []pdfObjRef
	var err error
	pos := 0
	for pos < len(inner) {
		pos = skipPDFWhitespaceAndComments(inner, pos)
		if pos >= len(inner) {
			break
		}
		if inner[pos] != '/' {
			if pos, err = skipPDFValue(inner, pos); err != nil {
				return nil, err
			}
			continue
		}
		_, next := readPDFName(inner, pos)
		pos = skipPDFWhitespaceAndComments(inner, next)
		if ref, endPos, ok := readPDFObjRef(inner, pos); ok {
			refs = append(refs, ref)
			pos = endPos
		} else if pos, err = skipPDFValue(inner, pos); err != nil {
			return nil, err
		}
	}
	return refs, nil
}

func skipPDFValue(data []byte, pos int) (int, error) {
	n := len(data)
	pos = skipPDFWhitespaceAndComments(data, pos)
	if pos >= n {
		return n, nil
	}
	switch data[pos] {
	case '<':
		if pos+1 < n && data[pos+1] == '<' {
			end := findDictEnd(data, pos)
			if end < 0 {
				return n, errors.New("malformed PDF: unterminated dictionary")
			}
			return end, nil
		}
		return skipHexString(data, pos), nil
	case '(':
		return skipLiteralString(data, pos), nil
	case '[':
		pos++
		depth := 1
		for pos < n && depth > 0 {
			switch data[pos] {
			case '(':
				pos = skipLiteralString(data, pos)
			case '<':
				if pos+1 < n && data[pos+1] == '<' {
					end := findDictEnd(data, pos)
					if end < 0 {
						return n, errors.New("malformed PDF: unterminated dictionary")
					}
					pos = end
				} else {
					pos = skipHexString(data, pos)
				}
			case '%':
				for pos < n && data[pos] != '\n' && data[pos] != '\r' {
					pos++
				}
			case '[':
				depth++
				pos++
			case ']':
				depth--
				pos++
			default:
				pos++
			}
		}
		return pos, nil
	case '/':
		_, next := readPDFName(data, pos)
		return next, nil
	default:
		// Check for indirect reference `N G R` (3 tokens) so we don't leave `G R` behind.
		if _, endPos, ok := readPDFObjRef(data, pos); ok {
			return endPos, nil
		}
		if isPDFDelimiter(data[pos]) {
			return pos, errors.New("malformed PDF: unexpected delimiter in dictionary")
		}
		for pos < n && !isPDFBoundary(data[pos]) {
			pos++
		}
		return pos, nil
	}
}

func readPDFString(data []byte, pos int) (string, int, bool) {
	n := len(data)
	if pos >= n {
		return "", pos, false
	}
	if data[pos] == '(' {
		end := skipLiteralString(data, pos)
		if end <= pos+1 || data[end-1] != ')' {
			return "", end, false
		}
		raw := unescapePDFLiteral(data[pos+1 : end-1])
		return decodePDFTextBytes(raw), end, true
	}
	if data[pos] == '<' && (pos+1 >= n || data[pos+1] != '<') {
		end := skipHexString(data, pos)
		if end <= pos+1 || data[end-1] != '>' {
			return "", end, false
		}
		var cleaned []byte
		for _, b := range data[pos+1 : end-1] {
			if !isPDFWhitespace(b) {
				cleaned = append(cleaned, b)
			}
		}
		if len(cleaned)%2 == 1 {
			cleaned = append(cleaned, '0')
		}
		raw := make([]byte, hex.DecodedLen(len(cleaned)))
		if _, err := hex.Decode(raw, cleaned); err != nil {
			return "", end, false
		}
		return decodePDFTextBytes(raw), end, true
	}
	return "", pos, false
}

func unescapePDFLiteral(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			continue
		}
		i++
		switch b[i] {
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case '\r':
			if i+1 < len(b) && b[i+1] == '\n' {
				i++
			}
		case '\n':
			// Line continuation
		case '(', ')', '\\':
			out = append(out, b[i])
		default:
			if b[i] >= '0' && b[i] <= '7' {
				val := int(b[i] - '0')
				for k := 0; k < 2 && i+1 < len(b) && b[i+1] >= '0' && b[i+1] <= '7'; k++ {
					i++
					val = val*8 + int(b[i]-'0')
				}
				out = append(out, byte(val&0xFF))
			} else {
				out = append(out, b[i])
			}
		}
	}
	return out
}

func decodePDFTextBytes(raw []byte) string {
	// UTF-16BE with BOM (standard for /UF in PDF/A-3).
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		body := raw[2:]
		u16 := make([]uint16, 0, len(body)/2)
		for i := 0; i+1 < len(body); i += 2 {
			u16 = append(u16, uint16(body[i])<<8|uint16(body[i+1]))
		}
		return string(utf16.Decode(u16))
	}
	// UTF-8 with BOM (PDF 2.0).
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		return string(raw[3:])
	}
	return string(raw)
}
