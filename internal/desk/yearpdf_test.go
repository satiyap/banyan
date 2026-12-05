package desk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satiyap/banyan/internal/db"
	"github.com/satiyap/banyan/internal/render"
	"github.com/satiyap/banyan/internal/webpdf"
)

// An engine that writes a placeholder and keeps the page it was handed.
func fakeEngine(pages *[]string) render.Engine {
	return func(htmlPath, pdfPath string, _ webpdf.Page) error {
		page, err := os.ReadFile(htmlPath)
		if err != nil {
			return err
		}
		*pages = append(*pages, string(page))
		return os.WriteFile(pdfPath, []byte(fakePDF), 0o644)
	}
}

// Invented figures throughout.
func TestYearReportOnPaper(t *testing.T) {
	cfg := configFor(t, t.TempDir())
	var pages []string
	app := newApp(t, cfg, Options{
		Today:    func() string { return "2026-11-23" },
		Renderer: &render.Renderer{Assets: cfg.Assets, Engine: fakeEngine(&pages)},
	})
	versioned := map[string]string{"X-Desk-Version": app.Version(), "Content-Type": "application/json"}
	post := func(path, body string) {
		t.Helper()
		if res := send(app, "POST", path, versioned, &body); res.Code != 200 {
			t.Fatalf("%s: %d %s", path, res.Code, res.Body)
		}
	}
	for _, c := range []struct {
		amt          int64
		date, status string
	}{
		{10_000_00, "2026-08-20", "printed"},
		{2_000_00, "2026-09-30", "logged"},
		{9_999_00, "2026-09-01", "void"},
		{5_000_00, "2026-12-01", "printed"},
		{7_000_00, "2027-01-05", "printed"},
	} {
		if _, err := app.db.AddCheque(db.NewCheque{
			db.F("payee", "Invented <Vendor>"), db.F("amount_paise", c.amt), db.F("amount_words", "x"),
			db.F("cheque_date", c.date), db.F("status", c.status),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Before a starting balance there is no income to report, and the report still stands.
	bare, err := app.buildYear(nil, nil)
	if err != nil || bare.Income != nil || bare.Year.Fy != 2026 || bare.Period != bare.Year {
		t.Fatalf("without a starting balance: %+v %v", bare, err)
	}

	post("/api/quarters/start", `{"fy":2026,"quarter":1,"closing":"1,00,000"}`)
	post("/api/quarters", `{"fy":2026,"quarter":2,"income":"30,000.50","outside":"3000"}`)
	post("/api/quarters/fund", `{"fy":2025,"fund":"60,00,000"}`)

	// The page's own projection: income up to the last finished quarter's,
	// expense up to the finished quarters' average, on top of what is in.
	y, err := app.buildYear(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	in := y.Income
	if in == nil || len(in.Rows) != 3 || in.StartLabel != "Q1 FY 2026–27" || in.StartPaise != 1_00_000_00 {
		t.Fatalf("income: %+v", in)
	}
	q2, q3, q4 := in.Rows[0], in.Rows[1], in.Rows[2]
	if q2.Projected() || q2.Income != 30_000_50 || q2.Expense != 15_000_00 || q2.Balance != 1_15_000_50 {
		t.Errorf("Q2, finished and entered: %+v", q2)
	}
	if !q3.Current || !q3.IncomeProjected || q3.Income != 30_000_50 || q3.IncomeIn != 0 ||
		!q3.ExpenseProjected || q3.Expense != 15_000_00 || q3.ExpenseIn != 5_000_00 || q3.Balance != 1_30_001_00 {
		t.Errorf("Q3, in hand: %+v", q3)
	}
	if !q4.Future || q4.Expense != 15_000_00 || q4.ExpenseIn != 7_000_00 || q4.Net != 15_000_50 || q4.Balance != 1_45_001_50 {
		t.Errorf("Q4, to come: %+v", q4)
	}
	if f := in.Fund; f == nil || f.Opening != 60_00_000_00 || f.Income != 90_001_50 || f.Expense != 45_000_00 ||
		f.Net != 45_001_50 || f.Closing != 60_45_001_50 || !f.Projected || f.Label != "FY 2026–27" {
		t.Errorf("the year against its fund: %+v", in.Fund)
	}
	if in.Elapsed < 0.57 || in.Elapsed > 0.59 {
		t.Errorf("23 November is %.3f of the way through its quarter", in.Elapsed)
	}

	// The PDF, for the year and for one quarter of it.
	pdf := get(app, "/api/reports/year.pdf?fy=2026")
	if pdf.Code != 200 || !strings.HasPrefix(pdf.Body.String(), "%PDF") || pdf.Header().Get("Content-Type") != "application/pdf" ||
		!strings.Contains(pdf.Header().Get("Content-Disposition"), `banyan-year-fy-2026-27.pdf`) {
		t.Fatalf("the PDF: %d %v", pdf.Code, pdf.Header())
	}
	page := pages[len(pages)-1]
	for _, text := range []string{"FY 2026–27 · April to March · Q3 in progress", "Invented &lt;Vendor&gt;", "Income and expense",
		"FY 2026–27: income covers expense.", "Who was paid"} {
		if !strings.Contains(page, text) {
			t.Errorf("the year's page does not say %q", text)
		}
	}
	if strings.Contains(page, "<Vendor>") || strings.Contains(page, "@page") || strings.Contains(page, "<script") {
		t.Errorf("the page handed to the engine is not safe to render as it is")
	}
	quarter := get(app, "/api/reports/year.pdf?fy=2026&quarter=2")
	if quarter.Code != 200 || !strings.Contains(quarter.Header().Get("Content-Disposition"), `banyan-year-fy-2026-27-q2.pdf`) ||
		!strings.Contains(pages[len(pages)-1], "paid in Q2 FY 2026–27.") {
		t.Errorf("one quarter: %d %v", quarter.Code, quarter.Header())
	}
	if _, err := os.Stat(filepath.Join(cfg.PDFDir)); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"/api/reports/year.pdf?quarter=5", "/api/reports/year.pdf?fy=1900", "/api/reports/year.html?quarter=0"} {
		if res := get(app, bad); res.Code != 400 {
			t.Errorf("%s: %d", bad, res.Code)
		}
	}
	if res := get(app, "/api/reports/year.pdf?fy=x"); res.Code != 422 {
		t.Errorf("a year that is not a number: %d", res.Code)
	}

	// The same page for a browser to print, which needs no engine.
	drawn := len(pages)
	html := get(app, "/api/reports/year.html?fy=2026&print=1")
	if html.Code != 200 || html.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
		html.Header().Get("Content-Disposition") != `inline; filename="banyan-year-fy-2026-27.html"` ||
		!strings.Contains(html.Body.String(), "@page{size:A4") || !strings.Contains(html.Body.String(), "print()") || len(pages) != drawn {
		t.Errorf("the page to print: %d %v", html.Code, html.Header())
	}
	if plain := get(app, "/api/reports/year.html?fy=2026"); plain.Code != 200 || strings.Contains(plain.Body.String(), "<script") {
		t.Errorf("the page for an app's engine: %d", plain.Code)
	}
}

// An app that only reads has no register: the server builds the page and
// this app's engine draws it.
func TestYearReportInAReadingApp(t *testing.T) {
	cfg := configFor(t, t.TempDir())
	var pages []string
	link := &fakeSync{readOnly: true}
	app := newApp(t, cfg, Options{Sync: link, Renderer: &render.Renderer{Assets: cfg.Assets, Engine: fakeEngine(&pages)}})

	pdf := get(app, "/api/reports/year.pdf?fy=2031&quarter=2")
	if pdf.Code != 200 || !strings.HasPrefix(pdf.Body.String(), "%PDF") ||
		!strings.Contains(pdf.Header().Get("Content-Disposition"), `banyan-year-fy-2031-32-q2.pdf`) {
		t.Fatalf("the PDF: %d %v %s", pdf.Code, pdf.Header(), pdf.Body)
	}
	if link.asked[len(link.asked)-1] != "/api/v1/reports/year.html?fy=2031&quarter=2" {
		t.Errorf("asked the server for %v", link.asked)
	}
	if len(pages) != 1 || pages[0] != "<!doctype html><title>an invented year</title>" {
		t.Errorf("drew %v", pages)
	}
	// A server from before this report says so, and nothing is drawn.
	if old := get(app, "/api/reports/year.pdf?fy=1999"); old.Code != 404 || !strings.Contains(old.Body.String(), "does not offer this report yet") || len(pages) != 1 {
		t.Errorf("an older server: %d %s", old.Code, old.Body)
	}
	// The monthly report comes the same way.
	months := get(app, "/api/reports/monthly.pdf?last=6")
	if months.Code != 200 || !strings.HasPrefix(months.Body.String(), "%PDF") ||
		!strings.Contains(months.Header().Get("Content-Disposition"), `banyan-monthly-last-6-months.pdf`) {
		t.Fatalf("the monthly PDF: %d %v %s", months.Code, months.Header(), months.Body)
	}
	if link.asked[len(link.asked)-1] != "/api/v1/reports/monthly.html?last=6" || len(pages) != 2 || pages[1] != "<!doctype html><title>invented months</title>" {
		t.Errorf("asked for %v, drew %v", link.asked, pages)
	}
}

// The monthly report as a page: the copy a member's browser prints, and the
// copy an app's engine draws. Invented figures.
func TestMonthlyReportPage(t *testing.T) {
	cfg := configFor(t, t.TempDir())
	var pages []string
	app := newApp(t, cfg, Options{
		Today:    func() string { return "2026-11-23" },
		Renderer: &render.Renderer{Assets: cfg.Assets, Engine: fakeEngine(&pages)},
	})
	if _, err := app.db.AddCheque(db.NewCheque{
		db.F("payee", "Invented <Vendor>"), db.F("amount_paise", int64(10_000_00)), db.F("amount_words", "x"),
		db.F("cheque_date", "2026-08-20"), db.F("status", "printed"),
	}); err != nil {
		t.Fatal(err)
	}
	html := get(app, "/api/reports/monthly.html?fy=2026&print=1")
	body := html.Body.String()
	if html.Code != 200 || html.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
		html.Header().Get("Content-Disposition") != `inline; filename="banyan-monthly-fy-2026-27.html"` ||
		!strings.Contains(body, "@page{size:A4") || !strings.Contains(body, "print()") ||
		!strings.Contains(body, "Invented &lt;Vendor&gt;") || strings.Contains(body, "<Vendor>") || len(pages) != 0 {
		t.Errorf("the page to print: %d %v", html.Code, html.Header())
	}
	plain := get(app, "/api/reports/monthly.html?last=6")
	if plain.Code != 200 || strings.Contains(plain.Body.String(), "<script") || strings.Contains(plain.Body.String(), "@page") ||
		plain.Header().Get("Content-Disposition") != `inline; filename="banyan-monthly-last-6-months.html"` {
		t.Errorf("the page for an app's engine: %d %v", plain.Code, plain.Header())
	}
	// The desk's own PDF is drawn from a page with no sheet and no script.
	if pdf := get(app, "/api/reports/monthly.pdf?fy=2026"); pdf.Code != 200 || len(pages) != 1 ||
		strings.Contains(pages[0], "@page") || strings.Contains(pages[0], "<script") {
		t.Errorf("the desk's PDF: %d", pdf.Code)
	}
	if res := get(app, "/api/reports/monthly.html?last=40"); res.Code == 200 {
		t.Errorf("forty months: %d", res.Code)
	}
}
