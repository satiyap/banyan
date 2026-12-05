package render

// The Year report as an A4 page: what the desk's Year page shows, laid out
// for paper. Every sum is the report's own, in paise; this only lays it out.
// Like the monthly report it is paperwork for a committee and never goes near
// the cheque printer.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/satiyap/banyan/internal/reports"
)

// YearReport is everything the page is drawn from.
type YearReport struct {
	// The whole financial year: categories keep the year's colours, and the
	// months are the year's.
	Year *reports.Report
	// What is in view: the year, or one quarter of it.
	Period *reports.Report
	// Income against expense, quarter by quarter. Nil without a starting balance.
	Income *YearIncome
}

// YearIncome is the quarters since the starting balance, projected to the end
// of the current financial year the way the desk's page projects them.
type YearIncome struct {
	StartLabel string
	StartPaise int64
	Rows       []IncomeRow
	// The year in view against the fund it started with. Nil without that fund.
	Fund *FundYear
	// How far through the current quarter today is, 0 to 1.
	Elapsed float64
}

// IncomeRow is one quarter. Income and Expense include what is projected;
// IncomeIn and ExpenseIn are what is in.
type IncomeRow struct {
	Fy, Quarter                       int
	Label                             string
	Current, Future                   bool
	Income, IncomeIn                  int64
	Expense, ExpenseIn                int64
	IncomeProjected, ExpenseProjected bool
	Net, Balance                      int64
}

// Projected reports a quarter with any projected figure.
func (r IncomeRow) Projected() bool { return r.IncomeProjected || r.ExpenseProjected }

// FundYear is a financial year against the accumulated fund it opened with.
type FundYear struct {
	Fy                                     int
	Label                                  string
	Opening, Income, Expense, Net, Closing int64
	Projected                              bool
}

const (
	incomeColour  = "#2a6fb0"
	expenseColour = "#a8503a"
	surplusColour = "#3f7d58"
	deficitColour = "#b3402e"
)

// yearLakhs is the desk's lakhs(paise, true): ₹5.9 lakh, ₹1.2 crore.
func yearLakhs(paise int64) string {
	r := float64(paise) / 100
	if r >= 1e7 {
		digits := 1
		if r >= 1e8 {
			digits = 0
		}
		return "₹" + fixed(r/1e7, digits) + " crore"
	}
	if r >= 1e5 {
		return "₹" + fixed(r/1e5, 1) + " lakh"
	}
	return inr(paise)
}

// inLakh is always lakh, so one sentence never mixes crore and lakh.
func inLakh(paise int64) string {
	if paise < 0 {
		paise = -paise
	}
	return "₹" + fixed(float64(paise)/1e7, 1) + " lakh"
}

func signedLakh(paise int64) string {
	if paise < 0 {
		return "−" + inLakh(paise)
	}
	return inLakh(paise)
}

// roundHalfUp is JavaScript's Math.round.
func roundHalfUp(x float64) int { return int(math.Floor(x + 0.5)) }

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func periodName(label string) string {
	name, _, _ := strings.Cut(label, " (")
	return name
}

var numberWords = []string{"no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve"}

// yearHeadline is the Year page's own headline and the sentence under it.
func yearHeadline(d *reports.Report) (head, lede string) {
	t := d.Totals
	quarter := d.Quarter != nil && *d.Quarter != 0
	name := periodName(d.Label)
	if t.Count == 0 {
		yet := ""
		if t.InProgress {
			yet = " yet"
		}
		return "Nothing paid in " + name + yet + ".", ""
	}
	when := "in " + d.Label
	switch {
	case quarter:
		when = "in " + name
	case t.InProgress:
		n := strconv.Itoa(t.MonthsElapsed)
		if t.MonthsElapsed >= 0 && t.MonthsElapsed < len(numberWords) {
			n = numberWords[t.MonthsElapsed]
		}
		when = "in " + n + " month" + plural(t.MonthsElapsed)
	}
	head = yearLakhs(t.Paise) + " paid " + when
	if t.InProgress && quarter {
		head += " so far"
	}
	head += "."

	if t.PerMonthPaise != 0 {
		lede = yearLakhs(t.PerMonthPaise) + " a month on average"
		if prev := t.Previous.PerMonthPaise; prev != 0 {
			pct := roundHalfUp(float64(t.PerMonthPaise-prev) / float64(prev) * 100)
			switch {
			case pct == 0:
				lede += ", the same as " + t.Previous.Label + "’s"
			case pct > 0:
				lede += fmt.Sprintf(", which is %d%% more than %s’s", pct, t.Previous.Label)
			default:
				lede += fmt.Sprintf(", which is %d%% less than %s’s", -pct, t.Previous.Label)
			}
		}
		lede += "."
	}
	cats := d.Categories
	if len(cats) >= 2 && cats[0].Share+cats[1].Share >= 0.4 {
		lede += fmt.Sprintf(" %s and %s are %d%% of everything.", cats[0].Category, cats[1].Category,
			roundHalfUp((cats[0].Share+cats[1].Share)*100))
	} else if len(cats) > 0 && cats[0].Share >= 0.3 {
		lede += fmt.Sprintf(" %s is %d%% of everything.", cats[0].Category, roundHalfUp(cats[0].Share*100))
	}
	return head, strings.TrimSpace(lede)
}

// fundSentence is the year against its fund, in the page's words.
func fundSentence(y *FundYear) (strong, rest string, over bool) {
	proj := ""
	if y.Projected {
		proj = " (projected)"
	}
	if y.Net >= 0 {
		return y.Label + ": income covers expense.",
			fmt.Sprintf(" Income %s, expense %s%s: %s added to the accumulated fund, %s → %s.",
				inLakh(y.Income), inLakh(y.Expense), proj, inLakh(y.Net), inLakh(y.Opening), inLakh(y.Closing)), false
	}
	used := "Taken from the accumulated fund"
	if y.Opening > 0 {
		used = fmt.Sprintf("%d%% of the %s accumulated fund used", roundHalfUp(float64(-y.Net)/float64(y.Opening)*100), inLakh(y.Opening))
	}
	return fmt.Sprintf("%s: expense runs %s over income%s.", y.Label, inLakh(y.Net), proj),
		" " + used + ", leaving " + signedLakh(y.Closing) + ".", true
}

func pct(share float64) string { return fixed(share*100, 1) + "%" }

// BuildYearHTML is the whole Year report as one self-contained page.
//
// forBrowser is the copy a member's own browser prints: it declares the sheet
// itself and opens the print dialog. The app's engine is given the sheet
// directly and must not be given it twice.
func (r *Renderer) BuildYearHTML(y *YearReport, today time.Time, forBrowser bool) (string, error) {
	fd, d := y.Year, y.Period
	colour := map[string]string{}
	for i, c := range fd.Categories {
		if i < len(colours) {
			colour[c.Category] = colours[i]
		}
	}
	colourOf := func(head string) string {
		if c, ok := colour[head]; ok {
			return c
		}
		return otherColour
	}
	sw := func(c string) string { return `<i class="sw" style="background:` + c + `"></i>` }
	t := d.Totals
	quarter := d.Quarter != nil && *d.Quarter != 0

	// Category by quarter (or by month, for a quarter).
	var byCategory strings.Builder
	if t.Count > 0 {
		byCategory.WriteString(`<div class="keep"><h2>By category</h2><table><thead><tr><th>Category</th>`)
		for _, c := range d.Columns {
			byCategory.WriteString(`<th class="num">` + e(c.Label) + `</th>`)
		}
		byCategory.WriteString(`<th class="num">Total</th><th class="num">Share</th></tr></thead><tbody>`)
		for _, c := range d.Categories {
			if c.Paise == 0 {
				continue
			}
			byCategory.WriteString(`<tr><th>` + sw(colourOf(c.Category)) + e(c.Category) + `</th>`)
			for _, p := range c.Columns {
				byCategory.WriteString(`<td class="num">` + money(p) + `</td>`)
			}
			byCategory.WriteString(`<td class="num strong">` + money(c.Paise) + `</td><td class="num">` + pct(c.Share) + `</td></tr>`)
		}
		byCategory.WriteString(`</tbody><tfoot><tr><th>Total</th>`)
		for _, p := range d.ColumnTotals {
			byCategory.WriteString(`<td class="num">` + money(p) + `</td>`)
		}
		byCategory.WriteString(`<td class="num">` + money(t.Paise) + `</td><td></td></tr></tfoot></table></div>`)
	}

	// The period's months, each split by category. Categories past the
	// coloured seven are one Other segment.
	var months []reports.ReportMonth
	for _, m := range fd.Months {
		if quarter && m.Quarter != *d.Quarter {
			continue
		}
		if !m.Future || m.Paise != 0 {
			months = append(months, m)
		}
	}
	top := int64(1)
	for _, m := range months {
		top = max(top, m.Paise)
	}
	var bars, legend strings.Builder
	anyOther := false
	for _, m := range months {
		bars.WriteString(`<div class="bar-row"><span class="bl">` + e(m.Label) + `</span><div class="bar">`)
		var other int64
		for _, h := range m.Heads {
			if _, ok := colour[h.Head]; !ok {
				other += h.Paise
			}
		}
		segment := func(c string, paise int64) {
			if paise > 0 {
				bars.WriteString(`<span style="background:` + c + `;width:` + fixed(float64(paise)/float64(top)*100, 2) + `%"></span>`)
			}
		}
		for i, c := range fd.Categories {
			if i < len(colours) {
				segment(colours[i], m.Heads.Get(c.Category))
			}
		}
		segment(otherColour, other)
		anyOther = anyOther || other > 0
		bars.WriteString(`</div><span class="num">` + money(m.Paise) + `</span></div>`)
	}
	for i, c := range fd.Categories {
		if i < len(colours) && c.Paise != 0 {
			legend.WriteString(`<span>` + sw(colours[i]) + e(c.Category) + `</span>`)
		}
	}
	if anyOther {
		legend.WriteString(`<span>` + sw(otherColour) + `Other</span>`)
	}
	monthsBlock := ""
	if len(months) > 0 && t.Count > 0 {
		monthsBlock = `<div class="keep"><h2>Month by month</h2><div class="legend">` + legend.String() + `</div>` + bars.String() + `</div>`
	}

	// Who was paid.
	var paid strings.Builder
	if len(d.Entities) > 0 {
		previous := periodName(t.Previous.Label)
		paid.WriteString(`<h2>Who was paid</h2><table class="paid"><thead><tr><th>Entity</th><th>Category</th><th class="num">Cheques</th>` +
			`<th class="num">Share</th><th class="num">Amount</th><th class="num">vs ` + e(previous) + `</th></tr></thead><tbody>`)
		for _, n := range d.Entities {
			sub := ""
			if n.PayeeName != n.EntityName {
				sub = `<small>pays ` + e(n.PayeeName) + `</small>`
			}
			change := ""
			switch {
			case n.PreviousPaise == 0 && n.Paise != 0:
				change = "new"
			case n.PreviousPaise != 0:
				p := roundHalfUp(float64(n.Paise-n.PreviousPaise) / float64(n.PreviousPaise) * 100)
				change = strconv.Itoa(p) + "%"
				if p > 0 {
					change = "+" + change
				}
			}
			paid.WriteString(`<tr><th>` + e(n.EntityName) + sub + `</th><td>` + sw(colourOf(n.Category)) + e(n.Category) + `</td>` +
				`<td class="num">` + strconv.Itoa(n.Count) + `</td><td class="num">` + pct(n.Share) + `</td>` +
				`<td class="num strong">` + money(n.Paise) + `</td><td class="num muted">` + change + `</td></tr>`)
		}
		paid.WriteString(`</tbody><tfoot><tr><th>Total</th><td></td><td class="num">` + strconv.Itoa(t.Count) + `</td><td></td>` +
			`<td class="num">` + money(t.Paise) + `</td><td></td></tr></tfoot></table>`)
	}

	fonts, err := r.reportFonts()
	if err != nil {
		return "", err
	}
	generated := fmt.Sprintf("%02d %s %d", today.Day(), monthNames[today.Month()-1], today.Year())
	eyebrow := e(fd.Label) + " · April to March"
	for _, q := range fd.Quarters {
		if q.State == "current" {
			eyebrow += " · Q" + strconv.Itoa(q.Quarter) + " in progress"
		}
	}
	head, lede := yearHeadline(d)
	kpis := ""
	if t.Count > 0 {
		kpis = `<div class="kpis"><div><b>` + inr(t.Paise) + `</b><span>total paid</span></div>
<div><b>` + inr(t.PerMonthPaise) + `</b><span>a month on average</span></div>
<div><b>` + strconv.Itoa(t.Count) + `</b><span>cheque` + plural(t.Count) + `</span></div>
<div><b>` + strconv.Itoa(t.EntityCount) + `</b><span>` + map[bool]string{true: "entity", false: "entities"}[t.EntityCount == 1] + ` paid</span></div></div>`
	}
	sheet, script := "", ""
	if forBrowser {
		m := reportPage.Margins
		sheet = fmt.Sprintf("@page{size:A4;margin:%gmm %gmm %gmm %gmm}@media screen{body{max-width:180mm;margin:12mm auto;padding:0 6mm}}",
			m[0], m[1], m[2], m[3])
		script = `<script>addEventListener("load",function(){setTimeout(function(){print()},200)})</script>`
	}

	return `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>` + e(periodName(d.Label)) + ` · Banyan year report</title><style>
` + fonts + reportCSS + yearCSS + sheet + `
</style></head><body>
<div class="mast"><b>Banyan</b><span>Year report · generated ` + generated + `</span></div>
<p class="eyebrow">` + eyebrow + `</p>
<h1>` + e(head) + `</h1><p class="lede">` + e(lede) + `</p>
` + kpis + byCategory.String() + monthsBlock + incomeBlock(y.Income) + paid.String() + `
<p class="foot">From the cheque register: every cheque written except void and misprinted ones, by cheque date, in whole rupees. One-off entities count under Misc unless another category is chosen.</p>
` + script + `</body></html>`, nil
}

// incomeBlock is income against expense: the sentence, the chart, the fund
// and the table of quarters.
func incomeBlock(in *YearIncome) string {
	if in == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<div class="keep"><h2>Income and expense</h2>`)
	anyProjected := false
	for _, r := range in.Rows {
		anyProjected = anyProjected || r.Projected()
	}
	if in.Fund != nil {
		strong, rest, over := fundSentence(in.Fund)
		class := "say"
		if over {
			class += " over"
		}
		b.WriteString(`<p class="` + class + `"><b>` + e(strong) + `</b>` + e(rest) + `</p>`)
	} else if n := len(in.Rows); n > 0 {
		end := in.Rows[n-1]
		since := end.Balance - in.StartPaise
		word, abs := "Surplus", since
		if since < 0 {
			word, abs = "Deficit", -since
		}
		projected := ""
		if anyProjected {
			projected = ", projected"
		}
		b.WriteString(`<p class="say"><b>` + word + ` of ` + yearLakhs(abs) + `</b> by the end of ` + e(end.Label) + projected +
			`: balance ` + yearLakhs(end.Balance) + `, from ` + yearLakhs(in.StartPaise) + ` at the start.</p>`)
	}
	if len(in.Rows) > 0 {
		b.WriteString(incomeChart(in) + `<div class="legend">` +
			`<span><i class="ln" style="background:` + incomeColour + `"></i>Income, running total</span>` +
			`<span><i class="ln" style="background:` + expenseColour + `"></i>Expense, running total</span>` +
			`<span><i class="ln dash"></i>Projected</span>` +
			`<span><i class="sw" style="background:` + surplusColour + `;opacity:.35"></i>Surplus</span>` +
			`<span><i class="sw" style="background:` + deficitColour + `;opacity:.35"></i>Deficit</span></div>`)
	}
	b.WriteString(`</div>`)
	if f := in.Fund; f != nil {
		top := float64(max(1, f.Opening, f.Closing))
		width := func(p int64) string { return fixed(float64(max(0, p))/top*100, 2) + "%" }
		change, changeColour := f.Net, surplusColour
		if f.Net < 0 {
			change, changeColour = f.Opening-max(0, f.Closing), deficitColour
		}
		projected, faded := "", ""
		if f.Projected {
			projected, faded = " projected", ";opacity:.55"
		}
		sign := "+"
		if f.Net < 0 {
			sign = "−"
		}
		b.WriteString(`<div class="keep fund"><div class="fund-head"><span>Accumulated fund</span><span>` +
			fmt.Sprintf("1 April %d: %s → 31 March %d: %s%s", f.Fy, signedLakh(f.Opening), f.Fy+1, signedLakh(f.Closing), projected) +
			`</span></div><div class="fund-track"><i style="background:#8a939b;width:` + width(min(f.Opening, f.Closing)) + `"></i>` +
			`<i style="background:` + changeColour + faded + `;width:` + width(change) + `"></i></div>` +
			`<p class="fund-foot">` + sign + inLakh(f.Net) + ` this year</p></div>`)
	}
	cell := func(total, in int64, projected bool) string {
		if !projected {
			return `<td class="num">` + inr(total) + `</td>`
		}
		note := "projected"
		if in != 0 {
			note = "projected · " + inr(in) + " in"
		}
		return `<td class="num proj">` + inr(total) + `<small>` + note + `</small></td>`
	}
	b.WriteString(`<div class="keep"><table class="income"><thead><tr><th>Quarter</th><th class="num">Income</th><th class="num">Expense</th>` +
		`<th class="num">Net</th><th class="num">Balance</th></tr></thead><tbody>` +
		`<tr><th>` + e(in.StartLabel) + ` · start</th><td></td><td></td><td></td><td class="num">` + inr(in.StartPaise) + `</td></tr>`)
	for _, r := range in.Rows {
		now := ""
		if r.Current {
			now = ` <span class="muted">· now</span>`
		}
		net := "+" + inr(r.Net)
		if r.Net < 0 {
			net = "−" + inr(-r.Net)
		}
		balance := `<td class="num">`
		if r.Projected() {
			balance = `<td class="num proj">`
		}
		b.WriteString(`<tr><th>` + e(r.Label) + now + `</th>` + cell(r.Income, r.IncomeIn, r.IncomeProjected) +
			cell(r.Expense, r.ExpenseIn, r.ExpenseProjected) + `<td class="num">` + net + `</td>` + balance + inr(r.Balance) + `</td></tr>`)
	}
	b.WriteString(`</tbody></table><p class="note">Expense is the cheques written, plus any other expense. Solid is in; dashed or italic is projected. ` +
		`The accumulated fund is from the audited balance sheet.</p></div>`)
	return b.String()
}

// incomeChart is the running totals of income and expense since the start,
// with the gap between them shaded as surplus or deficit. Solid is what is
// in, up to today; dashed is projected to the end of the year. Figures on
// the chart are ₹ lakh.
func incomeChart(in *YearIncome) string {
	const W, H, padL, padR, top, base = 1000.0, 300.0, 48.0, 150.0, 18.0, 270.0
	rows := in.Rows
	n := len(rows)
	slot := (W - padL - padR) / float64(n)
	xAt := func(k int) float64 { return padL + slot*float64(k) }
	lakh := func(p float64) string { return fixed(p/1e7, 1) }
	f := func(x float64) string { return fixed(x, 1) }

	// One set of points for both lines and the gap. Today sits inside the
	// current quarter, as far along as the calendar is.
	type point struct {
		x, inc, exp float64
		now         bool
	}
	pts := []point{{x: xAt(0)}}
	var inc, exp float64
	split := -1
	for i, r := range rows {
		if (r.Current || r.Future || r.Projected()) && split < 0 {
			split = len(pts) - 1
			if r.Current {
				pts = append(pts, point{x: xAt(i) + slot*in.Elapsed, inc: inc + float64(r.IncomeIn), exp: exp + float64(r.ExpenseIn), now: true})
				split = len(pts) - 1
			}
		}
		inc += float64(r.Income)
		exp += float64(r.Expense)
		pts = append(pts, point{x: xAt(i + 1), inc: inc, exp: exp})
	}
	if split < 0 {
		split = len(pts) - 1
	}
	peak := 1.0
	for _, p := range pts {
		peak = max(peak, p.inc, p.exp)
	}
	unit := math.Pow(10, math.Floor(math.Log10(peak))) / 5
	peak = math.Ceil(peak/unit) * unit
	y := func(p float64) float64 { return base - p/peak*(base-top) }

	var s strings.Builder
	fmt.Fprintf(&s, `<svg class="chart" viewBox="0 0 %g %g" role="img" aria-label="Running totals of income and expense since the start; the table below has the figures">`, W, H)
	for _, tick := range []float64{0, peak / 2, peak} {
		class := "grid"
		if tick == 0 {
			class = "zero"
		}
		fmt.Fprintf(&s, `<line class="%s" x1="%g" x2="%g" y1="%s" y2="%s"/><text class="tick" x="%g" y="%s" text-anchor="end">%s</text>`,
			class, padL, W-padR, f(y(tick)), f(y(tick)), padL-6, f(y(tick)+4), lakh(tick))
	}
	for i, r := range rows {
		fmt.Fprintf(&s, `<line class="zero" x1="%s" x2="%s" y1="%g" y2="%g"/>`, f(xAt(i+1)), f(xAt(i+1)), base, base+4)
		label := fmt.Sprintf("Q%d %02d–%02d", r.Quarter, r.Fy%100, (r.Fy+1)%100)
		if r.Current {
			label += " · now"
		}
		fmt.Fprintf(&s, `<text class="lab" x="%s" y="%g" text-anchor="middle">%s</text>`, f(xAt(i)+slot/2), H-10, label)
	}

	// The gap between the lines, split where they cross.
	shade := func(a, b point, projected bool) {
		fill, opacity := surplusColour, ".24"
		if (a.inc-a.exp)+(b.inc-b.exp) < 0 {
			fill = deficitColour
		}
		if projected {
			opacity = ".12"
		}
		fmt.Fprintf(&s, `<polygon fill="%s" opacity="%s" points="%s,%s %s,%s %s,%s %s,%s"/>`, fill, opacity,
			f(a.x), f(y(a.inc)), f(b.x), f(y(b.inc)), f(b.x), f(y(b.exp)), f(a.x), f(y(a.exp)))
	}
	for j := 1; j < len(pts); j++ {
		a, b := pts[j-1], pts[j]
		d1, d2 := a.inc-a.exp, b.inc-b.exp
		if d1*d2 < 0 {
			at := d1 / (d1 - d2)
			c := point{x: a.x + (b.x-a.x)*at, inc: a.inc + (b.inc-a.inc)*at}
			c.exp = c.inc
			shade(a, c, j > split)
			shade(c, b, j > split)
		} else {
			shade(a, b, j > split)
		}
	}

	series := func(value func(point) float64, colour string) float64 {
		line := func(list []point, dash string) {
			if len(list) < 2 {
				return
			}
			var points []string
			for _, p := range list {
				points = append(points, f(p.x)+","+f(y(value(p))))
			}
			fmt.Fprintf(&s, `<polyline fill="none" stroke="%s" stroke-width="2.5" stroke-linejoin="round" stroke-linecap="round"%s points="%s"/>`,
				colour, dash, strings.Join(points, " "))
		}
		line(pts[:split+1], "")
		line(pts[split:], ` stroke-dasharray="6 5"`)
		for j, p := range pts {
			switch {
			case j == 0:
			case p.now:
				fmt.Fprintf(&s, `<circle cx="%s" cy="%s" r="4.5" fill="%s" stroke="#fff" stroke-width="2"/>`, f(p.x), f(y(value(p))), colour)
			default:
				fmt.Fprintf(&s, `<circle cx="%s" cy="%s" r="3" fill="#fff" stroke="%s" stroke-width="2"/>`, f(p.x), f(y(value(p))), colour)
			}
		}
		return y(value(pts[len(pts)-1]))
	}
	yi := series(func(p point) float64 { return p.inc }, incomeColour)
	ye := series(func(p point) float64 { return p.exp }, expenseColour)
	for _, p := range pts {
		if p.now {
			fmt.Fprintf(&s, `<text class="tick" x="%s" y="%g" text-anchor="middle">today</text><line class="today" x1="%s" x2="%s" y1="%g" y2="%g"/>`,
				f(p.x), top-4, f(p.x), f(p.x), top, base)
		}
	}

	// Direct labels at the end, kept apart if the lines finish close together.
	end := pts[len(pts)-1]
	li, le := yi, ye
	if math.Abs(li-le) < 30 {
		mid, up := (li+le)/2, 1.0
		if li < le {
			up = -1
		}
		li, le = mid+up*15, mid-up*15
	}
	endX := xAt(n) + 8
	fmt.Fprintf(&s, `<text class="end" x="%s" y="%s">Income %s</text><text class="end" x="%s" y="%s">Expense %s</text>`,
		f(endX), f(li+4), lakh(end.inc), f(endX), f(le+4), lakh(end.exp))
	gap, word, fill := end.inc-end.exp, "Surplus", surplusColour
	if gap < 0 {
		gap, word, fill = -gap, "Deficit", deficitColour
	}
	projected := ""
	for _, r := range rows {
		if r.Projected() {
			projected = " projected"
		}
	}
	fmt.Fprintf(&s, `<text class="end" fill="%s" x="%s" y="%s">%s %s%s</text></svg>`, fill, f(endX), f(max(li, le)+24), word, lakh(gap), projected)
	return s.String()
}

const yearCSS = `
.kpis{flex-wrap:wrap}
th small,td small{display:block}
.muted{color:var(--muted);font-weight:400}
.paid tbody th{font-weight:500}.paid td .sw{vertical-align:baseline}
.paid tr{break-inside:avoid}
.say{margin:0 0 6pt;color:var(--ink-2)}.say b{color:var(--ink);font-weight:600}.say.over b{color:` + deficitColour + `}
.chart{display:block;width:100%;height:auto;margin:4pt 0}
.chart .grid{stroke:#e3e7e9;stroke-width:1}.chart .zero{stroke:#8a939b;stroke-width:1}
.chart .today{stroke:#b07a14;stroke-width:1;stroke-dasharray:2 3}
.chart text{font-family:"Geist",sans-serif;font-variant-numeric:tabular-nums}
.chart .tick{font-size:11px;fill:#6a737d}.chart .lab{font-size:12px;font-weight:500;fill:#3d4754}
.chart .end{font-size:13px;font-weight:500;fill:#3d4754}
.legend{flex-wrap:wrap;row-gap:3pt}
.ln{display:inline-block;width:12pt;height:2pt;margin-right:5pt;vertical-align:middle}
.ln.dash{height:0;border-top:1.5pt dashed var(--ink-2)}
.fund{margin:10pt 0 4pt}.fund-head{display:flex;justify-content:space-between;color:var(--ink-2);font-size:8.5pt;margin-bottom:3pt}
.fund-track{display:flex;height:9pt;background:#e9edef;border-radius:2pt;overflow:hidden}.fund-track i{display:block;height:100%}
.fund-foot{margin:3pt 0 0;color:var(--muted);font-size:8pt}
.income{margin-top:10pt}.income .proj{font-style:italic;color:var(--ink-2)}
.note{margin:5pt 0 0;color:var(--muted);font-size:7.5pt}`

// RenderYear writes the Year report as a PDF and returns its path.
func (r *Renderer) RenderYear(y *YearReport, outPdf string, today time.Time) (string, error) {
	html, err := r.BuildYearHTML(y, today, false)
	if err != nil {
		return "", err
	}
	return r.reportPDF(html, outPdf)
}

// RenderReportPage turns a report page that was built elsewhere (by the
// Banyan server, for an app that only reads) into a PDF.
func (r *Renderer) RenderReportPage(html, outPdf string) (string, error) {
	return r.reportPDF(html, outPdf)
}
