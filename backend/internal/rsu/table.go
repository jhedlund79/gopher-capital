package rsu

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// MaxFile is the largest file accepted for import.
const MaxFile = 5 << 20

const (
	maxUnzipped = 40 << 20
	maxRows     = 20_000
	maxCols     = 200
)

// table is one sheet as text cells. epoch is set in Excel files, where dates are
// numbers of days since then.
type table struct {
	name  string // of the sheet, when a workbook has several
	rows  [][]string
	epoch time.Time
}

// readTables reads a CSV or Excel (.xlsx) file.
func readTables(data []byte) ([]table, error) {
	switch {
	case len(data) == 0:
		return nil, errors.New("the file is empty")
	case len(data) > MaxFile:
		return nil, errors.New("the file is larger than 5 MB")
	case bytes.HasPrefix(data, []byte("%PDF")):
		return nil, errors.New("PDF files cannot be read reliably. Download the same report as CSV or Excel, or type the vests in")
	case bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}):
		return nil, errors.New("this is an old Excel (.xls) file. Open it and save it as .xlsx or CSV first")
	case bytes.HasPrefix(data, []byte("PK")):
		return readXLSX(data)
	}
	t, err := readCSV(data)
	if err != nil {
		return nil, err
	}
	return []table{t}, nil
}

func readCSV(data []byte) (table, error) {
	text := decodeText(data)
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return table{}, errors.New("this does not look like a CSV or Excel file")
	}
	sep := separator(text)
	r := csv.NewReader(strings.NewReader(text))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes, r.TrimLeadingSpace = sep, -1, true, sep != '\t' // it would swallow empty cells
	var t table
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			return t, nil
		}
		if err != nil {
			return table{}, fmt.Errorf("cannot read the CSV file: %w", err)
		}
		if len(t.rows) >= maxRows || len(rec) > maxCols {
			return table{}, errors.New("the file has too many rows or columns")
		}
		if sep == ';' && slices.ContainsFunc(rec, decimalComma.MatchString) {
			return table{}, errors.New("this file writes decimals with a comma. Save it with US number settings (312.44) and import that")
		}
		t.rows = append(t.rows, rec)
	}
}

// separator finds the one that splits the title row, which can be below a
// few lines of text, or else the most common one in the first line.
func separator(text string) rune {
	seps := []rune{',', '\t', ';'}
	lines := strings.SplitN(text, "\n", 61)
	for _, l := range lines[:min(len(lines), 60)] {
		for _, c := range seps {
			cells := strings.Split(l, string(c))
			for i := range cells {
				cells[i] = strings.Trim(cells[i], "\" \r")
			}
			if m := columns(cells); isSales(m) || isVests(m) {
				return c
			}
		}
	}
	best := ','
	for _, c := range seps {
		if strings.Count(lines[0], string(c)) > strings.Count(lines[0], string(best)) {
			best = c
		}
	}
	return best
}

// decimalComma matches "12,5", which files separated by semicolons use.
var decimalComma = regexp.MustCompile(`^\s*[$€]?\s*-?[0-9.]*[0-9],[0-9]+\s*$`)

// windows1252 are the characters 0x80 to 0x9F; the others are as in Unicode.
var windows1252 = []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")

// decodeText removes a byte-order mark and converts UTF-16 and Windows-1252.
func decodeText(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF) {
		le := b[0] == 0xFF
		var u []uint16
		for i := 2; i+1 < len(b); i += 2 {
			if le {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			}
		}
		return string(utf16.Decode(u))
	}
	if !utf8.Valid(b) && !bytes.Contains(b, []byte{0}) { // plain CSV from Excel
		var s strings.Builder
		for _, c := range b {
			if c >= 0x80 && c < 0xA0 {
				s.WriteRune(windows1252[c-0x80])
			} else {
				s.WriteRune(rune(c))
			}
		}
		return s.String()
	}
	return strings.TrimPrefix(string(b), "\uFEFF")
}

type xlsxText struct {
	T string `xml:"t"`
	R []struct {
		T string `xml:"t"`
	} `xml:"r"`
}

func (x xlsxText) String() string {
	s := x.T
	for _, r := range x.R {
		s += r.T
	}
	return s
}

func readXLSX(data []byte) ([]table, error) {
	bad := errors.New("this Excel file cannot be read. Save it as CSV and import that")
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, bad
	}
	left := int64(maxUnzipped)
	read := func(f *zip.File, v any) error {
		r, err := f.Open()
		if err != nil {
			return bad
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, left+1))
		if err != nil {
			return bad
		}
		if left -= int64(len(b)); left < 0 {
			return errors.New("the Excel file is too large when unpacked")
		}
		if err := xml.Unmarshal(b, v); err != nil {
			return bad
		}
		return nil
	}
	var shared struct {
		SI []xlsxText `xml:"si"`
	}
	for _, f := range z.File {
		if f.Name == "xl/sharedStrings.xml" {
			if err := read(f, &shared); err != nil {
				return nil, err
			}
		}
	}
	epoch := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	for _, f := range z.File {
		if f.Name != "xl/workbook.xml" {
			continue
		}
		var book struct {
			Pr struct {
				Date1904 string `xml:"date1904,attr"`
			} `xml:"workbookPr"`
		}
		if err := read(f, &book); err != nil {
			return nil, err
		}
		if v := book.Pr.Date1904; v == "1" || v == "true" { // older Mac workbooks
			epoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
		}
	}
	var out []table
	for _, f := range z.File {
		if ok, _ := path.Match("xl/worksheets/*.xml", f.Name); !ok {
			continue
		}
		var sheet struct {
			Rows []struct {
				C []struct {
					R  string   `xml:"r,attr"`
					T  string   `xml:"t,attr"`
					V  string   `xml:"v"`
					IS xlsxText `xml:"is"`
				} `xml:"c"`
			} `xml:"sheetData>row"`
		}
		if err := read(f, &sheet); err != nil {
			return nil, err
		}
		if len(sheet.Rows) > maxRows {
			return nil, errors.New("the file has too many rows or columns")
		}
		t := table{epoch: epoch}
		for _, r := range sheet.Rows {
			var row []string
			for _, c := range r.C {
				col := len(row)
				if n := columnIndex(c.R); n >= 0 {
					col = n
				}
				if col >= maxCols {
					continue
				}
				for len(row) <= col {
					row = append(row, "")
				}
				switch c.T {
				case "s":
					if k, err := strconv.Atoi(c.V); err == nil && k >= 0 && k < len(shared.SI) {
						row[col] = shared.SI[k].String()
					}
				case "inlineStr":
					row[col] = c.IS.String()
				default:
					row[col] = c.V
				}
			}
			t.rows = append(t.rows, row)
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, bad
	}
	if len(out) > 1 {
		for i := range out {
			out[i].name = "sheet " + strconv.Itoa(i+1)
		}
	}
	return out, nil
}

// columnIndex turns a cell reference such as "AB12" into 27, or -1.
func columnIndex(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		if n = n*26 + int(r-'A') + 1; n > 20_000 {
			return -1
		}
	}
	return n - 1
}
