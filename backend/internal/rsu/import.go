package rsu

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// Files are recognised by their column titles, not their names. Morgan
// Stanley at Work has several sites with different reports, so every field
// accepts the titles those reports are known to use, and an unknown file is
// refused with the titles it has.

type field int

const (
	fVestDate field = iota
	fShares
	fPrice
	fWithheld
	fNet
	fOrder
	fGrant
	fStatus
	fType
	fSymbol
	fPlanType
	fRecordType
	fSaleDate
	fAcquired
	fProceeds
)

// titles are the accepted column titles in lower case without punctuation,
// the preferred one first.
var titles = map[field][]string{
	fVestDate:   {"vest date", "vesting date", "release date", "vested date", "date vested", "date released"},
	fShares:     {"quantity", "shares vested", "vested shares", "vested qty", "vested quantity", "shares released", "quantity released", "released qty", "released quantity", "gross shares", "gross quantity", "number of shares", "shares", "qty"},
	fPrice:      {"price", "release price", "vest price", "fmv", "fair market value", "vest fmv", "vest date fmv", "fmv at vest", "fair market value per share", "market value per share", "market price", "market price per share", "price per share", "taxable price"},
	fWithheld:   {"shares withheld", "withheld shares", "withheld qty", "withheld quantity", "shares withheld for taxes", "shares traded for taxes", "shares sold for taxes", "shares sold to cover", "sharestraded"},
	fNet:        {"net share proceeds", "net shares", "net quantity", "shares issued", "shares delivered", "net shares released", "shares deposited"},
	fOrder:      {"order number", "release reference number", "reference number", "release number", "confirmation number"},
	fGrant:      {"grant name", "grant number", "grant id", "award number", "award id", "award", "grant", "plan", "plan name"},
	fStatus:     {"status", "order status"},
	fType:       {"type", "transaction type", "event type"},
	fSymbol:     {"symbol", "ticker"},
	fPlanType:   {"plan type", "benefit type"},
	fRecordType: {"record type"},
	fSaleDate:   {"date sold", "sale date", "sell date", "sold date"},
	fAcquired:   {"date acquired", "acquisition date", "acquired date"},
	fProceeds:   {"total proceeds", "proceeds", "gross proceeds", "sale proceeds", "net proceeds"},
}

func normalize(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

// columns maps fields to column numbers for a title row.
func columns(row []string) map[field]int {
	at := map[string]int{}
	for i, c := range row {
		if n := normalize(c); n != "" {
			if _, dup := at[n]; !dup {
				at[n] = i
			}
		}
	}
	out := map[field]int{}
	for f, names := range titles {
		for _, n := range names {
			if i, ok := at[n]; ok {
				out[f] = i
				break
			}
		}
	}
	return out
}

func has(m map[field]int, fs ...field) bool {
	for _, f := range fs {
		if _, ok := m[f]; !ok {
			return false
		}
	}
	return true
}

func isSales(m map[field]int) bool {
	return has(m, fSaleDate, fShares, fProceeds) && (has(m, fAcquired) || has(m, fVestDate))
}

func isVests(m map[field]int) bool { return has(m, fVestDate, fShares) && !has(m, fSaleDate) }

// parsed is what a file contains.
type parsed struct {
	sales   bool
	rows    []parsedRow
	skipped []Skipped
}

type parsedRow struct {
	line     int
	vest     Vest // for a vest file
	sale     Sale // for a sales file, with acquired
	acquired string
	order    string
	grant    string
}

// Skipped is a line that was not imported.
type Skipped struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// parse reads a downloaded vest history or gain/loss file.
func parse(data []byte, symbol string) (parsed, error) {
	tabs, err := readTables(data)
	if err != nil {
		return parsed{}, err
	}
	var seen []string
	for _, t := range tabs {
		for h, row := range t.rows {
			if h >= 60 { // titles are near the top
				break
			}
			m := columns(row)
			if isSales(m) || isVests(m) {
				return parseRows(t, h, m, symbol)
			}
			if len(m) >= 2 && len(seen) == 0 {
				for _, c := range row {
					if c = strings.TrimSpace(c); c != "" && len(c) <= 40 && len(seen) < 25 {
						seen = append(seen, c)
					}
				}
			}
		}
	}
	if len(seen) > 0 {
		return parsed{}, fmt.Errorf("this file does not say enough about each vest. Its columns are: %s. A vest file needs a vest or release date and a number of shares; a gain/loss file needs the date acquired, date sold, shares and proceeds", strings.Join(seen, ", "))
	}
	return parsed{}, errors.New("no vest or gain/loss table found in this file")
}

func parseRows(t table, header int, m map[field]int, symbol string) (parsed, error) {
	out := parsed{sales: isSales(m)}
	for k, row := range t.rows[header+1:] {
		line := header + k + 2
		get := func(f field) string {
			if i, ok := m[f]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		dateField := fVestDate
		if out.sales {
			dateField = fSaleDate
		}
		rawDate, rawShares := get(dateField), get(fShares)
		if rawDate == "" { // totals, footnotes and blank lines
			if rawShares != "" && !strings.Contains(strings.ToLower(strings.Join(row, " ")), "total") && get(fRecordType) == "" {
				out.skip(line, "no date")
			}
			continue
		}
		if strings.EqualFold(normalize(get(fRecordType)), "summary") {
			continue // adds up the lines below it
		}
		if s := strings.ToUpper(get(fSymbol)); s != "" && s != symbol {
			out.skip(line, "another stock: "+clip(s, 12))
			continue
		}
		if p := normalize(get(fPlanType)); p != "" && !strings.HasPrefix(p, "rs") && !strings.Contains(p, "restricted") {
			out.skip(line, "not a stock award: "+clip(get(fPlanType), 30))
			continue
		}
		if s := normalize(get(fStatus)); strings.Contains(s, "cancel") || strings.Contains(s, "reject") || strings.Contains(s, "forfeit") {
			out.skip(line, "status: "+clip(get(fStatus), 30))
			continue
		}
		if ty := normalize(get(fType)); !out.sales && (strings.Contains(ty, "sale") || strings.Contains(ty, "dividend") || strings.Contains(ty, "withdraw")) {
			out.skip(line, "not a vest: "+clip(get(fType), 30))
			continue
		}
		date, err := parseDate(rawDate, t.excel)
		if err != nil {
			if normalize(rawDate) != "" && !strings.ContainsAny(rawDate, "0123456789") {
				continue // a footnote or a repeated title
			}
			out.skip(line, err.Error())
			continue
		}
		shares, err := parseNumber(rawShares)
		if err != nil || shares <= 0 {
			out.skip(line, "no number of shares")
			continue
		}
		r := parsedRow{line: line, order: get(fOrder), grant: clip(get(fGrant), maxGrant)}
		if out.sales {
			acq := get(fVestDate)
			if acq == "" {
				acq = get(fAcquired)
			}
			if r.acquired, err = parseDate(acq, t.excel); err != nil {
				out.skip(line, "no date acquired")
				continue
			}
			proceeds, err := parseNumber(get(fProceeds))
			if err != nil || proceeds < 0 {
				out.skip(line, "no proceeds")
				continue
			}
			r.sale = Sale{Date: date, Shares: microShares(shares), Proceeds: money.Nearest(proceeds), Source: "import"}
			if err := r.sale.Validate(); err != nil {
				out.skip(line, err.Error())
				continue
			}
		} else {
			v := Vest{Date: date, Grant: r.grant, Shares: microShares(shares), Source: "import"}
			if raw := get(fPrice); raw != "" {
				p, err := parseNumber(raw)
				if err != nil || p < 0 {
					out.skip(line, "the price cannot be read")
					continue
				}
				v.Price = PriceFromFloat(p)
			}
			if raw := get(fWithheld); raw != "" {
				w, err := parseNumber(raw)
				if err != nil {
					out.skip(line, "the shares withheld cannot be read")
					continue
				}
				v.Withheld = microShares(math.Abs(w))
			} else if raw := get(fNet); raw != "" {
				n, err := parseNumber(raw)
				if err != nil {
					out.skip(line, "the net shares cannot be read")
					continue
				}
				v.Withheld = v.Shares - microShares(n)
			}
			if err := v.Validate(); err != nil {
				out.skip(line, err.Error())
				continue
			}
			r.vest = v
		}
		out.rows = append(out.rows, r)
	}
	if len(out.rows) == 0 && len(out.skipped) == 0 {
		return out, errors.New("the table in this file is empty")
	}
	out.key()
	return out, nil
}

// key gives every row a value that is the same in a later download.
func (p *parsed) key() {
	n := map[string]int{}
	for i := range p.rows {
		r := &p.rows[i]
		var k string
		switch {
		case p.sales:
			k = strings.Join([]string{"s", r.acquired, r.sale.Date, r.sale.Shares.String(), r.sale.Proceeds.String(), r.grant}, "|")
		case r.order != "":
			k = strings.Join([]string{"v", r.vest.Date, "#" + clip(r.order, 40)}, "|")
		default:
			k = strings.Join([]string{"v", r.vest.Date, r.vest.Shares.String(), r.grant}, "|")
		}
		n[k]++
		if n[k] > 1 { // identical lines are separate lots
			k += "|" + strconv.Itoa(n[k])
		}
		r.vest.Key, r.sale.Key = k, k
	}
}

func (p *parsed) skip(line int, reason string) {
	p.skipped = append(p.skipped, Skipped{Line: line, Reason: reason})
}

func microShares(f float64) money.Shares {
	return money.Shares(math.Round(f * float64(money.ShareUnit)))
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		r = r[:n]
	}
	return strings.ToValidUTF8(string(r), "")
}

var dateFormats = []string{
	"2006-01-02", "1/2/2006", "1/2/06", "1-2-2006", "2-Jan-2006", "2-Jan-06", "2 Jan 2006", "Jan 2, 2006", "January 2, 2006", "2 January 2006", "20060102",
	"2006-01-02 15:04:05", "2006-01-02T15:04:05", "1/2/2006 15:04", "1/2/2006 15:04:05", "1/2/2006 3:04:05 PM",
}

// parseDate reads US dates (month first) and, in Excel files, day numbers.
func parseDate(s string, excel bool) (string, error) {
	s = strings.TrimSpace(s)
	if excel {
		if f, err := strconv.ParseFloat(s, 64); err == nil && f > 20_000 && f < 80_000 {
			return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(f)).Format(time.DateOnly), nil
		}
	}
	for _, f := range dateFormats {
		if t, err := time.Parse(f, s); err == nil {
			d := t.Format(time.DateOnly)
			if _, err := checkDate(d); err != nil {
				return "", err
			}
			return d, nil
		}
	}
	return "", fmt.Errorf("the date %q cannot be read", clip(s, 30))
}

// parseNumber reads "$1,234.56", "312.45 USD" or "(12)".
func parseNumber(s string) (float64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "USD", ""))
	neg := strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")")
	s = strings.NewReplacer("$", "", ",", "", "(", "", ")", "", " ", "", "\u00a0", "").Replace(s)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.Abs(f) > 1e12 {
		return 0, errors.New("not a number")
	}
	if neg {
		f = -f
	}
	return f, nil
}

// Change is one line of an import and what happens to it.
type Change struct {
	Line   int    `json:"line"`
	Action string `json:"action"` // add | update | same | skip
	Reason string `json:"reason,omitempty"`
	Vest   *Vest  `json:"vest,omitempty"`
	Sale   *Sale  `json:"sale,omitempty"`
	Of     string `json:"of,omitempty"` // for a sale: the vest date it belongs to
}

// Plan is what importing a file would do.
type Plan struct {
	Kind    string   `json:"kind"` // vests | sales
	Changes []Change `json:"changes"`
	Adds    int      `json:"adds"`
	Updates int      `json:"updates"`
	Same    int      `json:"same"`
	Skips   int      `json:"skips"`
	Applied bool     `json:"applied"`
}

// plan compares a file with what is stored. It changes nothing.
func plan(p parsed, vests []Vest, sales []Sale) Plan {
	out := Plan{Kind: "vests", Changes: []Change{}}
	add := func(c Change) {
		switch c.Action {
		case "add":
			out.Adds++
		case "update":
			out.Updates++
		case "same":
			out.Same++
		default:
			out.Skips++
		}
		out.Changes = append(out.Changes, c)
	}
	if p.sales {
		out.Kind = "sales"
		all := slices.Clone(sales)
		for _, r := range p.rows {
			s := r.sale
			c := Change{Line: r.line, Action: "add", Sale: &s, Of: r.acquired}
			if slices.ContainsFunc(sales, func(x Sale) bool { return x.Key == s.Key }) {
				c.Action = "same"
				add(c)
				continue
			}
			c.Action, c.Reason = "skip", "no vest on "+r.acquired+" with that many shares left. Import or enter the vests first"
			for _, v := range vests {
				if v.Date != r.acquired {
					continue
				}
				if slices.ContainsFunc(sales, func(x Sale) bool {
					return x.Source == "manual" && x.VestID == v.ID && x.Date == s.Date && x.Shares == s.Shares
				}) {
					c.Action, c.Reason = "same", "already entered by hand"
					break
				}
				s.VestID = v.ID
				if err := checkSales(v, append(slices.Clone(all), s)); err == nil {
					all = append(all, s)
					c.Action, c.Reason = "add", ""
					break
				}
			}
			add(c)
		}
	} else {
		taken := map[int64]bool{}
		for _, r := range p.rows {
			v := r.vest
			c := Change{Line: r.line, Action: "add", Vest: &v}
			i := slices.IndexFunc(vests, func(x Vest) bool { return x.Key == v.Key })
			if i < 0 {
				// the same vest typed in earlier
				i = slices.IndexFunc(vests, func(x Vest) bool {
					return x.Source == "manual" && x.Date == v.Date && x.Shares == v.Shares && !taken[x.ID]
				})
			}
			if i >= 0 {
				old := vests[i]
				taken[old.ID] = true
				v.ID = old.ID
				if v.Price == 0 {
					v.Price = old.Price
				}
				if v.Withheld == 0 {
					v.Withheld = old.Withheld
				}
				if old.Grant != "" { // a name given here stays
					v.Grant = old.Grant
				}
				same := old
				same.Key, same.Source = v.Key, v.Source
				if c.Action = "update"; same == v {
					c.Action = "same"
				}
				if err := checkSales(v, sales); err != nil {
					c.Action, c.Reason = "skip", err.Error()
				}
			}
			add(c)
		}
	}
	for _, s := range p.skipped {
		add(Change{Line: s.Line, Action: "skip", Reason: s.Reason})
	}
	slices.SortStableFunc(out.Changes, func(a, b Change) int { return a.Line - b.Line })
	return out
}
