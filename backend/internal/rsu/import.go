package rsu

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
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
	fCover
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
// the preferred one first: a title that says it is about the vest before a
// general one.
var titles = map[field][]string{
	fVestDate:   {"vest date", "vesting date", "release date", "vested date", "date vested", "date released"},
	fShares:     {"shares vested", "vested shares", "vested qty", "vested quantity", "shares released", "quantity released", "released qty", "released quantity", "gross shares", "gross quantity", "quantity", "number of shares", "shares", "qty"},
	fPrice:      {"release price", "vest price", "vest fmv", "vest date fmv", "fmv at vest", "taxable price", "fmv", "fair market value", "fair market value per share", "price", "market value per share", "market price", "market price per share", "price per share"},
	fWithheld:   {"shares withheld", "withheld shares", "withheld qty", "withheld quantity", "shares withheld for taxes"},
	fCover:      {"shares sold to cover", "shares sold for taxes", "shares traded for taxes", "sharestraded"}, // read when none were withheld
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
	sheet   string // while reading one
	sales   bool
	deleted map[string]bool // keys of imported sales the user deleted
	rows    []parsedRow
	skipped []Skipped
}

type parsedRow struct {
	sheet    string
	line     int
	vest     Vest // for a vest file
	sale     Sale // for a sales file, with acquired
	acquired string
	order    string
	grant    string
	note     string // shown when the line is added
	today    bool   // the price is from a market price column, which can be today's
}

// Skipped is a line that was not imported.
type Skipped struct {
	Sheet  string `json:"sheet,omitempty"`
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// parse reads a downloaded vest history or gain/loss file. A workbook can
// have one sheet per grant, so all sheets of the first kind found are read.
func parse(data []byte, symbol string) (parsed, error) {
	tabs, err := readTables(data)
	if err != nil {
		return parsed{}, err
	}
	return parseTables(tabs, symbol)
}

func parseTables(tabs []table, symbol string) (parsed, error) {
	var seen []string
	var all []parsed
	for _, t := range tabs {
		for h, row := range t.rows {
			if h >= 60 { // titles are near the top
				break
			}
			m := columns(row)
			if isSales(m) || isVests(m) {
				if d := dayFirst(t.rows[h+1:], m); d != "" {
					return parsed{}, fmt.Errorf("the date %q in this file has the day first. Dates are read as month/day/year, so set the report or the spreadsheet to US dates and save it again", clip(d, 30))
				}
				if len(all) > 0 && all[0].sales != isSales(m) {
					other := parsed{sheet: t.name}
					other.skip(h+1, "this sheet lists "+map[bool]string{true: "sales", false: "vests"}[isSales(m)]+". Save it as its own CSV file to import it")
					all = append(all, other)
				} else {
					all = append(all, parseRows(t, h, m, symbol))
				}
				break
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
	if len(all) > 0 {
		return merge(all)
	}
	if len(seen) > 0 {
		return parsed{}, fmt.Errorf("this file does not say enough about each vest. Its columns are: %s. A vest file needs a vest or release date and a number of shares; a gain/loss file needs the date acquired, date sold, shares and proceeds", strings.Join(seen, ", "))
	}
	return parsed{}, errors.New("no vest or gain/loss table found in this file")
}

// merge joins the sheets of a workbook. A line that is also on an earlier
// sheet, such as an overview next to the details, counts once.
func merge(all []parsed) (parsed, error) {
	out := parsed{sales: all[0].sales}
	seen := map[string]bool{}
	for _, p := range all {
		p.key()
		earlier := slices.Clone(out.rows)
		// The same line first, then one that only one side names.
		twins := pair(p.rows, earlier, 2, func(r, x parsedRow, rank int) bool {
			return r.sameNumbers(x) && (rank == 0 && x.vest.Key == r.vest.Key || rank == 1 && x.named() != r.named())
		})
		for i, r := range p.rows {
			base := r.vest.Key // the sale has the same one
			if twin := twins[i]; twin >= 0 {
				x := earlier[twin]
				if x.named() { // or the same line, named too
					p.skip(r.line, "also on "+x.sheet)
					continue
				}
				if r.named() { // the details replace the overview
					out.rows[twin] = r
					out.skipped = append(out.skipped, Skipped{Sheet: x.sheet, Line: x.line, Reason: "also on " + r.sheet})
					delete(seen, x.vest.Key)
					seen[base] = true
					continue
				}
			}
			if k := slices.IndexFunc(earlier, r.sameNumbers); k >= 0 {
				r.note = "a line with the same date and shares is on " + earlier[k].sheet + ". Check that it is another grant"
			}
			k := base
			for n := 2; seen[k]; n++ {
				k = base + "|sheet" + strconv.Itoa(n)
			}
			r.vest.Key, r.sale.Key = k, k
			seen[k] = true
			out.rows = append(out.rows, r)
		}
		out.skipped = append(out.skipped, p.skipped...)
	}
	if len(out.rows) == 0 && len(out.skipped) == 0 {
		return out, errors.New("the table in this file is empty")
	}
	return out, nil
}

// named reports whether the line says which order or grant it belongs to.
func (r parsedRow) named() bool { return r.order != "" || r.grant != "" }

func (r parsedRow) sameNumbers(x parsedRow) bool {
	return sameLot(r.vest, x.vest) && r.acquired == x.acquired && r.sale.Date == x.sale.Date && r.sale.Shares == x.sale.Shares && r.sale.Proceeds == x.sale.Proceeds
}

// asOf leaves out sales dated after today, marks 0 shares withheld as not known yet for vests that have
// not happened, and drops their price: a schedule can show today's.
func (p *parsed) asOf(today string) {
	if p.sales {
		p.rows = slices.DeleteFunc(p.rows, func(r parsedRow) bool {
			if r.sale.Date <= today {
				return false
			}
			p.skipped = append(p.skipped, Skipped{Sheet: r.sheet, Line: r.line, Reason: "the sale date is in the future"})
			return true
		})
		return
	}
	for i := range p.rows {
		if v := &p.rows[i].vest; v.Date >= today && v.Withheld == 0 {
			v.WithheldKnown = false
		}
		if v := &p.rows[i].vest; v.Date > today {
			v.Price = 0
		}
	}
}

func parseRows(t table, header int, m map[field]int, symbol string) parsed {
	out := parsed{sales: isSales(m), sheet: t.name}
	for k, row := range t.rows[header+1:] {
		line := header + k + 2
		get := func(f field) string { // "--" and "N/A" are empty too
			if i, ok := m[f]; ok && i < len(row) {
				if n := normalize(row[i]); n != "" && n != "n a" && n != "na" {
					return strings.TrimSpace(row[i])
				}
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
		if ty := normalize(get(fType)); !out.sales && (strings.Contains(ty, "sale") || strings.Contains(ty, "sell") || strings.Contains(ty, "sold") || strings.Contains(ty, "dividend") || strings.Contains(ty, "withdraw")) {
			out.skip(line, "not a vest: "+clip(get(fType), 30))
			continue
		}
		date, err := parseDate(rawDate, t.epoch)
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
		r := parsedRow{sheet: t.name, line: line, order: plain(get(fOrder)), grant: clip(plain(get(fGrant)), maxGrant)}
		if out.sales {
			acq := get(fVestDate)
			if acq == "" {
				acq = get(fAcquired)
			}
			if r.acquired, err = parseDate(acq, t.epoch); err != nil {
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
			number := func(f field) string { // "--" and "N/A" mean not known yet
				if raw := get(f); strings.ContainsAny(raw, "0123456789") {
					return raw
				}
				return ""
			}
			if raw := number(fPrice); raw != "" {
				p, err := parseNumber(raw)
				if err != nil || p < 0 {
					out.skip(line, "the price cannot be read")
					continue
				}
				v.Price = PriceFromFloat(p)
				r.today = strings.HasPrefix(normalize(t.rows[header][m[fPrice]]), "market")
			}
			taxes := number(fWithheld)
			if w, err := parseNumber(taxes); err != nil || w == 0 {
				if c := number(fCover); c != "" && (taxes == "" || err == nil) {
					taxes = c
				}
			}
			if raw := taxes; raw != "" {
				w, err := parseNumber(raw)
				if err != nil {
					out.skip(line, "the shares withheld cannot be read")
					continue
				}
				v.Withheld, v.WithheldKnown = microShares(math.Abs(w)), true
			}
			if raw := number(fNet); raw != "" && v.Withheld == 0 { // also when another column than the one read has the taxes
				n, err := parseNumber(raw)
				if err != nil {
					out.skip(line, "the net shares cannot be read")
					continue
				}
				if n > 0 && (!v.WithheldKnown || microShares(n) < v.Shares) { // 0 before the release: not known yet
					v.Withheld, v.WithheldKnown = v.Shares-microShares(n), true
				}
			}
			if v.Withheld == 0 && v.Price == 0 { // without a price it may be from before the release
				v.WithheldKnown = false
			}
			if err := v.Validate(); err != nil {
				out.skip(line, err.Error())
				continue
			}
			r.vest = v
		}
		out.rows = append(out.rows, r)
	}
	return out
}

// plain keeps the separator of the keys out of a name.
func plain(s string) string { return strings.ReplaceAll(s, "|", "/") }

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
			k = strings.Join([]string{"v", r.vest.Date, "#" + clip(r.order, 40), r.vest.Shares.String()}, "|") // one order can cover several lots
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
	p.skipped = append(p.skipped, Skipped{Sheet: p.sheet, Line: line, Reason: reason})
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

var slashDate = regexp.MustCompile(`^([0-9]{1,2})[/-]([0-9]{1,2})[/-][0-9]{2,4}\b`)

// dayFirst returns a date that only makes sense with the day first. Others in
// the same file, such as 05/02/2026, would be read wrong without notice.
func dayFirst(rows [][]string, m map[field]int) string {
	for _, row := range rows {
		for _, f := range []field{fVestDate, fSaleDate, fAcquired} {
			i, ok := m[f]
			if !ok || i >= len(row) {
				continue
			}
			if p := slashDate.FindStringSubmatch(strings.TrimSpace(row[i])); p != nil {
				first, _ := strconv.Atoi(p[1])
				second, _ := strconv.Atoi(p[2])
				if first > 12 && second <= 12 {
					return row[i]
				}
			}
		}
	}
	return ""
}

// parseDate reads US dates (month first) and, in Excel files, numbers of days
// since epoch.
func parseDate(s string, epoch time.Time) (string, error) {
	s = strings.TrimSpace(s)
	if !epoch.IsZero() {
		if f, err := strconv.ParseFloat(s, 64); err == nil && f > 20_000 && f < 80_000 {
			return epoch.AddDate(0, 0, int(f)).Format(time.DateOnly), nil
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

// grouped is a number with commas as thousands separators only.
var grouped = regexp.MustCompile(`^-?[0-9]{1,3}(,[0-9]{3})+(\.[0-9]*)?$`)

// parseNumber reads "$1,234.56", "312.45 USD" or "(12)".
func parseNumber(s string) (float64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "USD", ""))
	neg := strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")")
	s = strings.NewReplacer("$", "", "(", "", ")", "", " ", "", "\u00a0", "").Replace(s)
	if strings.Contains(s, ",") && !grouped.MatchString(s) {
		return 0, errors.New("not a number") // "12,5" is not 125
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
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
	Sheet  string `json:"sheet,omitempty"`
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
	if p.sales {
		out.Kind = "sales"
		out.Changes = append(out.Changes, planSales(p.rows, vests, sales, p.deleted)...)
	} else {
		out.Changes = append(out.Changes, planVests(p.rows, vests, sales)...)
	}
	for _, s := range p.skipped {
		out.Changes = append(out.Changes, Change{Sheet: s.Sheet, Line: s.Line, Action: "skip", Reason: s.Reason})
	}
	for _, c := range out.Changes {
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
	}
	slices.SortStableFunc(out.Changes, func(a, b Change) int {
		return cmp.Or(cmp.Compare(len(a.Sheet), len(b.Sheet)), strings.Compare(a.Sheet, b.Sheet), a.Line-b.Line)
	})
	return out
}

// pair finds the stored entry of every file line: match is tried with rank 0
// for all lines first, then rank 1 and so on, and a stored entry is used
// once. The result has an index into stored, or -1.
func pair[S any](rows []parsedRow, stored []S, ranks int, match func(r parsedRow, x S, rank int) bool) []int {
	out := make([]int, len(rows))
	for i := range out {
		out[i] = -1
	}
	taken := make([]bool, len(stored))
	for rank := range ranks {
		for i, r := range rows {
			if out[i] >= 0 {
				continue
			}
			for j, x := range stored {
				if !taken[j] && match(r, x, rank) {
					out[i], taken[j] = j, true
					break
				}
			}
		}
	}
	return out
}

func sameLot(a, b Vest) bool { return a.Date == b.Date && a.Shares == b.Shares }

// sameVest recognises a vest typed in by hand or taken from another report:
// the same day and number of shares, unless both name a different order or
// grant.
func sameVest(r parsedRow, x Vest) bool { return sameLot(x, r.vest) && sameName(r, x) }

// moved recognises a scheduled vest that was released a few days earlier or
// later, such as after a weekend. Only the one of the release has a price.
func moved(r parsedRow, x Vest) bool {
	return (x.Price == 0) != (r.vest.Price == 0) && daysApart(r, x) && (r.grant == "" || x.Grant == "" || r.grant == x.Grant)
}

// daysApart is true for as many shares of the same grant within a few days.
func daysApart(r parsedRow, x Vest) bool {
	a, err1 := checkDate(x.Date)
	b, err2 := checkDate(r.vest.Date)
	return err1 == nil && err2 == nil && x.Shares == r.vest.Shares &&
		b.Sub(a).Abs() <= 5*24*time.Hour && sameName(r, x)
}

// sameName is false when both name a different order or grant.
func sameName(r parsedRow, x Vest) bool {
	if x.Key == "" {
		return true
	}
	parts := strings.Split(x.Key, "|") // as made by key: v, date, then #order or shares and grant
	hasOrder := len(parts) > 2 && strings.HasPrefix(parts[2], "#")
	switch {
	case hasOrder != (r.order != ""):
		return true
	case hasOrder: // the numbers can differ from the key after a correction by hand
		return parts[2] == "#"+clip(r.order, 40)
	default:
		return r.grant == "" || len(parts) > 3 && (parts[3] == "" || parts[3] == r.grant)
	}
}

func planVests(rows []parsedRow, vests []Vest, sales []Sale) []Change {
	at := pair(rows, vests, 4, func(r parsedRow, x Vest, rank int) bool {
		switch rank {
		case 0:
			return x.Key == r.vest.Key
		case 1:
			return sameVest(r, x) && x.Grant == r.grant
		case 2:
			return sameVest(r, x)
		default:
			return moved(r, x)
		}
	})
	var out []Change
	for i, r := range rows {
		v := r.vest
		c := Change{Sheet: r.sheet, Line: r.line, Action: "add", Vest: &v}
		if at[i] < 0 {
			if slices.ContainsFunc(vests, func(x Vest) bool { return sameLot(x, v) }) {
				c.Reason = "a vest with this date and number of shares is already here under another order or grant. Check that it is not the same one"
			} else if r.order != "" && slices.ContainsFunc(vests, func(x Vest) bool {
				return strings.HasPrefix(x.Key, "v|"+v.Date+"|#"+clip(r.order, 40)+"|")
			}) {
				c.Reason = "another vest here has the same date and order number with other shares. Check that this one does not replace it"
			} else if r.order == "" && slices.ContainsFunc(vests, func(x Vest) bool { return x.Date == v.Date && x.Grant == v.Grant }) {
				c.Reason = "another vest here has the same date and grant with other shares, as after a stock split. Check that this one does not replace it"
			} else if slices.ContainsFunc(vests, func(x Vest) bool { return daysApart(r, x) }) {
				c.Reason = "a vest of as many shares a few days earlier or later is already here. Check that it is not the same one"
			} else {
				c.Reason = r.note
			}
			out = append(out, c)
			continue
		}
		old := vests[at[i]]
		v.ID, v.Saved = old.ID, old.Saved
		if old.Price > 0 && v.Price == 0 && old.Date != v.Date { // the plan, after the release moved it
			v.Date = old.Date
		}
		if old.Price == 0 && moved(r, old) && old.Date != v.Date {
			c.Reason = "planned for " + old.Date
			old.Date = v.Date
		}
		if old.WithheldKnown && old.Withheld > 0 && v.WithheldKnown && v.Withheld == 0 {
			c.Reason = "the file says no shares were withheld, before it was " + old.Withheld.String()
		}
		if old.Key != "" { // stays recognisable in the report it came from
			v.Key = old.Key
		}
		if v.Price == 0 || r.today && old.Price != 0 {
			v.Price = old.Price
		} else if old.Price != 0 && v.Price != old.Price && old.Source != "manual" {
			c.Reason = fmt.Sprintf("the price at vest changes from $%.2f to $%.2f", float64(old.Price)/float64(money.ShareUnit), float64(v.Price)/float64(money.ShareUnit))
		}
		if !v.WithheldKnown {
			v.Withheld, v.WithheldKnown = old.Withheld, old.WithheldKnown
		}
		if old.Grant != "" { // a name given here stays
			v.Grant = old.Grant
		}
		if old.Source == "manual" { // what was typed or corrected by hand stays
			file := v
			v.Source, v.Date, v.Shares = old.Source, old.Date, old.Shares
			if old.Price != 0 {
				v.Price = old.Price
			}
			if old.WithheldKnown {
				v.Withheld, v.WithheldKnown = old.Withheld, true
			}
			if v.Date != file.Date || v.Shares != file.Shares || v.Price != file.Price || v.Withheld != file.Withheld {
				c.Reason = "the file has other numbers than you entered. Yours are kept"
			}
		}
		if c.Reason == "" && old.Key != r.vest.Key && old.Grant != "" && r.grant != "" && old.Grant != r.grant {
			c.Reason = "taken as your vest of " + old.Grant + "; the file says " + r.grant + ". If those are two grants, add this vest by hand"
		}
		if c.Action = "update"; vests[at[i]] == v {
			c.Action = "same"
		}
		if err := v.Validate(); err != nil {
			c.Action, c.Reason = "skip", err.Error()
		} else if err := checkSales(v, sales); err != nil {
			c.Action, c.Reason = "skip", err.Error()
		}
		out = append(out, c)
	}
	return out
}

// coverDays is how long after a vest its sale for taxes can be booked.
const coverDays = 7

func soonAfter(vest, sale string) bool {
	v, err1 := checkDate(vest)
	s, err2 := checkDate(sale)
	return err1 == nil && err2 == nil && !s.After(v.AddDate(0, 0, coverDays))
}

// soldForTaxes finds the new sales that look like shares sold to pay taxes,
// in one or several parts. They are already left out of the vest as withheld.
func soldForTaxes(rows []parsedRow, at []int, vests []Vest) map[int]bool {
	out := map[int]bool{}
	about := func(a, b money.Shares) bool { return max(a-b, b-a) < min(money.ShareUnit, b/2) } // b/2: none is not about a few
	early := map[string][]int{}                                                                // open lines by vest date
	for i, r := range rows {
		if at[i] < 0 && soonAfter(r.acquired, r.sale.Date) {
			early[r.acquired] = append(early[r.acquired], i)
		}
	}
	for date, lines := range early {
		var open []Vest
		for _, v := range vests {
			if v.Date == date && v.Withheld > 0 {
				open = append(open, v)
			}
		}
		// take marks the lines that fit if together they are what want says.
		take := func(want money.Shares, fit func(r parsedRow) bool) bool {
			var sum money.Shares
			var got []int
			for _, i := range lines {
				if !out[i] && fit(rows[i]) {
					sum, got = sum+rows[i].sale.Shares, append(got, i)
				}
			}
			if !about(sum, want) {
				return false
			}
			for _, i := range got {
				out[i] = true
			}
			return true
		}
		// other is true when the line names the grant of another vest that day.
		other := func(r parsedRow, of ...Vest) bool {
			same := func(v Vest) bool { return v.Date == date && v.Grant == r.grant }
			return r.grant != "" && !slices.ContainsFunc(of, same) && slices.ContainsFunc(vests, same)
		}
		slices.SortStableFunc(lines, func(a, b int) int { return strings.Compare(rows[a].sale.Date, rows[b].sale.Date) }) // taxes come first
		single := func(v Vest) bool {
			for _, i := range lines {
				if !out[i] && !other(rows[i], v) && about(rows[i].sale.Shares, v.Withheld) {
					out[i] = true
					return true
				}
			}
			return false
		}
		open = slices.DeleteFunc(open, func(v Vest) bool {
			return take(v.Withheld, func(r parsedRow) bool { return r.grant != "" && r.grant == v.Grant })
		})
		open = slices.DeleteFunc(open, single)
		var all money.Shares
		for _, v := range open {
			all += v.Withheld
		}
		take(all, func(r parsedRow) bool { return !other(r, open...) })
	}
	return out
}

// nearly allows for fees: 1% apart at most.
func nearly(a, b money.Cents) bool { return max(a-b, b-a) <= max(a, b)/100 }

// deletedBefore finds the new sales that were deleted here, also when they
// come from another report that names a grant or leaves it out.
func deletedBefore(rows []parsedRow, at []int, deleted map[string]bool) map[int]bool {
	var open []parsedRow
	var index []int
	for i, r := range rows {
		if at[i] < 0 {
			open, index = append(open, r), append(index, i)
		}
	}
	// As made by key: s, acquired, sold, shares, proceeds, grant.
	split := func(key string) (lot string, proceeds money.Cents, grant string) {
		parts := strings.Split(key, "|")
		if len(parts) < 6 {
			return key, 0, ""
		}
		f, _ := parseNumber(parts[4])
		return strings.Join(parts[:4], "|"), money.Nearest(f), parts[5]
	}
	out := map[int]bool{}
	for i, j := range pair(open, slices.Sorted(maps.Keys(deleted)), 2, func(r parsedRow, key string, rank int) bool {
		if rank == 0 {
			return key == r.sale.Key
		}
		a, p, g := split(r.sale.Key)
		b, q, h := split(key)
		return a == b && nearly(p, q) && (g == "" || h == "" || g == h)
	}) {
		out[index[i]] = j >= 0
	}
	return out
}

func planSales(rows []parsedRow, vests []Vest, sales []Sale, deleted map[string]bool) []Change {
	lot := map[int64]Vest{}
	for _, v := range vests {
		lot[v.ID] = v
	}
	at := pair(rows, sales, 3, func(r parsedRow, x Sale, rank int) bool {
		if rank == 0 {
			return x.Key == r.sale.Key
		}
		return lot[x.VestID].Date == r.acquired && x.Date == r.sale.Date && x.Shares == r.sale.Shares &&
			(x.Proceeds == r.sale.Proceeds || rank == 2 && (x.Source == "manual" || nearly(x.Proceeds, r.sale.Proceeds))) // before or after fees
	})
	all := slices.Clone(sales)
	taxes := soldForTaxes(rows, at, vests)
	gone := deletedBefore(rows, at, deleted)
	var out []Change
	for i, r := range rows {
		s := r.sale
		c := Change{Sheet: r.sheet, Line: r.line, Action: "skip", Sale: &s, Of: r.acquired}
		if at[i] >= 0 {
			if c.Action = "same"; sales[at[i]].Source == "manual" {
				c.Reason = "already entered by hand"
			} else if sales[at[i]].Proceeds != s.Proceeds {
				c.Reason = "already here with proceeds of " + sales[at[i]].Proceeds.String() + ", as before or after fees. That stays"
			}
			out = append(out, c)
			continue
		}
		if gone[i] {
			c.Reason = "you deleted this sale before. To bring it back, record it by hand"
			out = append(out, c)
			continue
		}
		var of []Vest // the same grant first
		for _, same := range []bool{true, false} {
			for _, v := range vests {
				if v.Date == r.acquired && (v.Grant == r.grant) == same {
					of = append(of, v)
				}
			}
		}
		similar := slices.ContainsFunc(sales, func(x Sale) bool {
			return lot[x.VestID].Date == r.acquired && x.Date == s.Date && x.Shares == s.Shares
		})
		c.Reason = "no vest on " + r.acquired + " with that many shares left. Import or enter the vests first"
		if taxes[i] {
			c.Reason = "looks like the shares sold for taxes, which are already left out of this vest. If it was your own sale, record it by hand"
			out = append(out, c)
			continue
		}
		if len(of) > 0 && soonAfter(r.acquired, s.Date) && slices.ContainsFunc(of, func(v Vest) bool { return !v.WithheldKnown }) {
			c.Reason = "sold soon after the vest, perhaps for taxes. Enter the shares withheld for the vest first (0 if none), then import again"
			out = append(out, c)
			continue
		}
		for _, v := range of {
			s.VestID = v.ID
			if err := checkSales(v, append(slices.Clone(all), s)); err == nil {
				all = append(all, s)
				c.Action, c.Reason = "add", r.note
				if c.Reason == "" && r.grant != "" && v.Grant != "" && r.grant != v.Grant {
					c.Reason = "the file says grant " + r.grant + ", but this goes to the vest of " + v.Grant + ". If that is another grant, import its vests first"
				}
				if c.Reason == "" && similar {
					c.Reason = "a sale of as many shares of this vest on the same day is already here with other proceeds. Check that it is not the same one"
				}
				if c.Reason == "" && v.Withheld > 0 && soonAfter(v.Date, s.Date) {
					c.Reason = "soon after the vest. If these shares were sold for taxes, delete this sale after the import: they are already left out"
				}
				break
			}
		}
		out = append(out, c)
	}
	return out
}
