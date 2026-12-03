package receipt

import (
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// Read detects the format of a charging receipt or monthly statement (Factur-X / ZUGFeRD
// PDF/A-3, standalone EN 16931 CII XML, or Runsten EN 16931 CSV) from its leading bytes
// and filename extension, then parses it into core.ReceiptLine values.
func Read(file string, r io.Reader) (Result, error) {
	head := make([]byte, 1024)
	n, err := io.ReadFull(r, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return Result{}, fmt.Errorf("read receipt header: %w", err)
	}
	head = head[:n]
	if len(head) == 0 {
		return Result{}, &FormatError{Reason: prefix(file, "file is empty")}
	}

	combined := io.MultiReader(bytes.NewReader(head), r)
	ext := strings.ToLower(filepath.Ext(file))

	// Check PDF magic at the start of the file (allowing leading whitespace/NUL).
	// A CSV whose first-row note mentions "%PDF-" will not start with %PDF-.
	if bytes.HasPrefix(bytes.TrimLeft(head, " \t\r\n\x00"), []byte("%PDF-")) {
		return ReadPDF(file, combined)
	}

	// Check XML magic (optional UTF-8 BOM + ASCII whitespace followed by '<').
	trimmed := bytes.TrimPrefix(head, []byte{0xEF, 0xBB, 0xBF})
	trimmed = bytes.TrimLeft(trimmed, " \t\r\n")
	if len(trimmed) > 0 && trimmed[0] == '<' {
		return ReadCII(file, combined)
	}

	// Extension fallback gives clear format-specific errors for malformed .pdf/.xml files
	// and handles PDFs with leading non-whitespace preamble before %PDF-.
	switch ext {
	case ".pdf":
		return ReadPDF(file, combined)
	case ".xml":
		return ReadCII(file, combined)
	default:
		return ReadCSV(file, combined)
	}
}
