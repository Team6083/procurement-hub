// Package csvio reads and writes the CSV files users exchange with
// spreadsheets: UTF-8 with BOM, commas, RFC 4180 quoting.
package csvio

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/shopspring/decimal"
)

const bom = "\ufeff"

// Cell is a value that is safe to open in a spreadsheet. Build it with Text,
// Int or Amount, never by converting user text.
type Cell string

// formula reports whether a spreadsheet could read the text as a formula.
func formula(s string) bool { return s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) }

// Text guards free text against formula injection with a leading apostrophe.
func Text(s string) Cell {
	if formula(s) {
		return Cell("'" + s)
	}
	return Cell(s)
}

// Int is a whole number.
func Int(n int) Cell { return Cell(strconv.Itoa(n)) }

// Amount is a number with a fixed count of decimals; nil is blank. A negative
// amount gets no apostrophe, so spreadsheets can still add it up.
func Amount(d *decimal.Decimal, digits int) Cell {
	if d == nil {
		return ""
	}
	return Cell(d.StringFixed(int32(digits)))
}

// File is a CSV download.
type File struct {
	Name   string // may contain any characters
	Header []string
	Rows   [][]Cell
}

// Bytes encodes the file.
func (f *File) Bytes() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(bom)
	w := csv.NewWriter(&b)
	w.UseCRLF = true
	if err := w.Write(f.Header); err != nil {
		return nil, err
	}
	rec := make([]string, len(f.Header))
	for _, r := range f.Rows {
		if len(r) != len(rec) {
			return nil, fmt.Errorf("csv %s: row has %d cells, want %d", f.Name, len(r), len(rec))
		}
		for i, c := range r {
			rec[i] = string(c)
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

// Serve sends the file as a download.
func (f *File) Serve(w http.ResponseWriter) error {
	b, err := f.Bytes()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", disposition(f.Name))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
	return nil
}

// disposition names the download: an ASCII fallback and the exact name encoded per RFC 5987.
func disposition(name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || strings.ContainsRune(`"\/%`, r) {
			return '_'
		}
		return r
	}, name)
	return `attachment; filename="` + ascii + `"; filename*=UTF-8''` + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

// Row is one data row. Number is its row in a spreadsheet (the header is 1).
type Row struct {
	Number int
	Cells  map[string]string // by column, trimmed; absent when the row is shorter
	Extra  bool              // has text beyond the last column
}

// SyntaxError is a file that is not readable as CSV.
type SyntaxError struct {
	Row int
	Msg string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("row %d: %s", e.Row, e.Msg) }

// ErrTooManyRows is a file with more than the allowed data rows.
var ErrTooManyRows = errors.New("too many rows")

// Read parses a file: the header (lower-cased and trimmed) and the rows that are
// not blank. The apostrophe Text adds is removed again.
func Read(data []byte, maxRows int) ([]string, []Row, error) {
	if !utf8.Valid(data) {
		return nil, nil, &SyntaxError{Row: 1, Msg: "The file is not UTF-8."}
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte(bom))))
	r.FieldsPerRecord = -1
	var header []string
	var rows []Row
	number, nextLine := 0, 1
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			return header, rows, nil
		}
		if err != nil {
			msg := err.Error()
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				number += 1 + pe.StartLine - nextLine
				msg = pe.Err.Error()
			}
			return nil, nil, &SyntaxError{Row: max(number, 1), Msg: msg}
		}
		// A quoted cell may span lines, and the reader skips empty lines; neither may shift the row number.
		line, _ := r.FieldPos(0)
		number += 1 + line - nextLine
		nextLine = line + 1
		blank := true
		for i := range rec {
			nextLine += strings.Count(rec[i], "\n")
			rec[i] = strings.TrimSpace(rec[i])
			blank = blank && rec[i] == ""
		}
		if header == nil {
			header = rec
			for i := range header {
				header[i] = strings.ToLower(header[i])
			}
			continue
		}
		if blank {
			continue
		}
		if len(rows) == maxRows {
			return nil, nil, ErrTooManyRows
		}
		row := Row{Number: number, Cells: map[string]string{}}
		for i, v := range rec {
			if i >= len(header) {
				row.Extra = row.Extra || v != ""
				continue
			}
			if strings.HasPrefix(v, "'") && formula(v[1:]) {
				v = v[1:]
			}
			row.Cells[header[i]] = v
		}
		rows = append(rows, row)
	}
}
