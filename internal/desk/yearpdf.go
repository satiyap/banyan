package desk

// The Year report on paper: the page the desk's Year screen shows, as an A4
// PDF, or as a page a member's own browser prints. It reads the same reports
// the screen reads and changes nothing.

import (
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/satiyap/banyan/internal/render"
	"github.com/satiyap/banyan/internal/reports"
)

// projectQuarters is the Year page's own projection (year.js): what is in is
// kept; the rest of a quarter is projected on top of it. Income is projected
// up to the usual quarter's, the last finished quarter that was entered.
// Expense, for the quarter in hand and those to come, up to the average of
// the finished quarters. A quarter already past its projection shows what is in.
func projectQuarters(set *quarterSet) []render.IncomeRow {
	qs := set.quarters
	var usual, usualAny *int64
	var doneSpent, done int64
	for i := range qs {
		q := &qs[i]
		paid := q.Entered && q.IncomePaise != 0
		if paid {
			usualAny = &q.IncomePaise
		}
		if !q.Current && !q.Future {
			done++
			doneSpent += q.SpentPaise
			if paid {
				usual = &q.IncomePaise
			}
		}
	}
	if usual == nil {
		usual = usualAny
	}
	balance := set.start.ClosingPaise
	out := make([]render.IncomeRow, 0, len(qs))
	for _, q := range qs {
		open := q.Current || q.Future
		var incomeIn int64
		if q.Entered {
			incomeIn = q.IncomePaise
		}
		income := incomeIn
		if usual != nil && (open || !q.Entered) {
			income = max(incomeIn, *usual)
		}
		expense := q.SpentPaise
		if open && done > 0 {
			// Rounded to the nearest paisa, halves up, as the page rounds it.
			expense = max(expense, (2*doneSpent+done)/(2*done))
		}
		balance += income - expense
		out = append(out, render.IncomeRow{
			Fy: int(q.Fy), Quarter: int(q.Quarter), Label: q.Label, Current: q.Current, Future: q.Future,
			Income: income, IncomeIn: incomeIn, Expense: expense, ExpenseIn: q.SpentPaise,
			IncomeProjected: income > incomeIn, ExpenseProjected: expense > q.SpentPaise,
			Net: income - expense, Balance: balance,
		})
	}
	return out
}

// yearAgainstFund is a year against the accumulated fund it started with: the
// audited fund at 31 March of the year before. Nil without that fund or
// without that year's quarters.
func yearAgainstFund(set *quarterSet, rows []render.IncomeRow, fy int) *render.FundYear {
	var opening *int64
	for i := range set.funds {
		if int(set.funds[i].Fy) == fy-1 {
			opening = &set.funds[i].FundPaise
		}
	}
	out := &render.FundYear{Fy: fy, Label: reports.FyLabel(fy)}
	found := false
	for _, r := range rows {
		if r.Fy == fy {
			found = true
			out.Income += r.Income
			out.Expense += r.Expense
			out.Projected = out.Projected || r.Projected()
		}
	}
	if opening == nil || !found {
		return nil
	}
	out.Opening, out.Net = *opening, out.Income-out.Expense
	out.Closing = out.Opening + out.Net
	return out
}

// quarterElapsed is how far through its quarter a day is, from 0 to 1.
func quarterElapsed(today string) float64 {
	now, err := time.Parse("2006-01-02", today)
	if err != nil {
		return 0
	}
	first := time.Month((int(now.Month())-1)/3*3 + 1)
	from := time.Date(now.Year(), first, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 3, 0)
	return min(1, max(0, float64(now.Add(12*time.Hour).Sub(from))/float64(to.Sub(from))))
}

// buildYear is the Year report for a financial year, or one quarter of it,
// with income against expense where a starting balance has been set.
func (a *App) buildYear(fy, quarter *int64) (*render.YearReport, error) {
	year, err := a.buildReport(fy, nil)
	if err != nil {
		return nil, err
	}
	out := &render.YearReport{Year: year, Period: year}
	if quarter != nil {
		at := int64(year.Fy)
		if out.Period, err = a.buildReport(&at, quarter); err != nil {
			return nil, err
		}
	}
	set, err := a.quarterData()
	if err != nil {
		return nil, err
	}
	if set.start != nil {
		rows := projectQuarters(set)
		out.Income = &render.YearIncome{
			StartLabel: set.start.Label, StartPaise: set.start.ClosingPaise, Rows: rows,
			Fund: yearAgainstFund(set, rows, year.Fy), Elapsed: quarterElapsed(a.today()),
		}
	}
	return out, nil
}

// yearFileName is "banyan-year-fy-2026-27" or "banyan-year-fy-2026-27-q2".
func yearFileName(y *render.YearReport) string {
	words := strings.FieldsFunc(reports.FyLabel(y.Year.Fy), func(r rune) bool { return r == ' ' })
	name := "banyan-year-fy-" + strings.Replace(words[len(words)-1], "–", "-", 1)
	if q := y.Period.Quarter; q != nil && *q != 0 {
		name += "-q" + strconv.Itoa(*q)
	}
	return name
}

func (a *App) yearQuery(rq *req) (*render.YearReport, error) {
	fy := rq.queryInt("fy", optionalInt)
	quarter := rq.queryInt("quarter", optionalInt)
	if err := rq.check(); err != nil {
		return nil, err
	}
	return a.buildYear(fy, quarter)
}

// yearReportPage is the Year report as one self-contained page. It needs no
// PDF engine, so the Banyan server can answer it for members: with print=1 it
// is the copy a browser prints, and without it the copy an app that only
// reads turns into a PDF with its own engine.
func (a *App) yearReportPage(rq *req) (*response, error) {
	forBrowser := rq.queryStr("print", str(strOptions{def: def("")})) == "1"
	y, err := a.yearQuery(rq)
	if err != nil {
		return nil, err
	}
	html, err := a.renderer.BuildYearHTML(y, time.Now(), forBrowser)
	if err != nil {
		if isType(err, "RenderError") {
			return nil, refuse(http.StatusInternalServerError, "the report could not be rendered: "+message(err))
		}
		return nil, err
	}
	return &response{
		status: http.StatusOK,
		header: [][2]string{
			{"Content-Type", "text/html; charset=utf-8"},
			{"Content-Disposition", `inline; filename="` + yearFileName(y) + `.html"`},
			{"Cache-Control", "no-store"},
		},
		body: []byte(html),
	}, nil
}

// yearReportPDF is the Year report as an A4 PDF, for a committee meeting or the file.
func (a *App) yearReportPDF(rq *req) (*response, error) {
	y, err := a.yearQuery(rq)
	if err != nil {
		return nil, err
	}
	name := yearFileName(y) + ".pdf"
	folder, err := os.MkdirTemp(a.cfg.PDFDir, "banyan-report-")
	if err != nil {
		return nil, err
	}
	path, err := a.renderer.RenderYear(y, filepath.Join(folder, name), time.Now())
	if err != nil {
		if isType(err, "RenderError") {
			return nil, refuse(http.StatusInternalServerError, "the report could not be rendered: "+message(err))
		}
		return nil, err
	}
	return a.pdfResponse(path, name)
}

// readerYearPDF is the same PDF in an app that only reads: the Banyan server
// builds the page from the register it holds, and this app's own engine turns
// it into a PDF. The register never comes here.
func (a *App) readerYearPDF(rawQuery string) (*response, error) {
	reply, err := a.syncer.Read("/api/v1/reports/year.html" + rawQuery)
	if err != nil {
		return nil, err
	}
	defer reply.Body.Close()
	data, err := io.ReadAll(io.LimitReader(reply.Body, 8<<20))
	if err != nil {
		return nil, notConnected("The Banyan server could not be reached. Check the internet connection.")
	}
	if reply.StatusCode == http.StatusNotFound {
		return nil, refuse(http.StatusNotFound, "The Banyan server does not offer this report yet.")
	}
	if reply.StatusCode != http.StatusOK {
		return &response{status: reply.StatusCode, header: [][2]string{{"Content-Type", reply.Header.Get("Content-Type")}}, body: data}, nil
	}
	name := "banyan-year.pdf"
	if _, params, err := mime.ParseMediaType(reply.Header.Get("Content-Disposition")); err == nil {
		if base := filepath.Base(strings.TrimSuffix(params["filename"], ".html")); strings.HasPrefix(base, "banyan-year") {
			name = base + ".pdf"
		}
	}
	folder, err := os.MkdirTemp(a.cfg.PDFDir, "banyan-report-")
	if err != nil {
		return nil, err
	}
	path, err := a.renderer.RenderReportPage(string(data), filepath.Join(folder, name))
	if err != nil {
		return nil, refuse(http.StatusInternalServerError, "the report could not be rendered: "+message(err))
	}
	return a.pdfResponse(path, name)
}
