package render

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/satiyap/banyan/internal/calibration"
	"github.com/satiyap/banyan/internal/reports"
	"github.com/satiyap/banyan/internal/webpdf"
)

// WebKit works on the main thread, so the tests run beside it.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	done := make(chan struct{})
	code := 0
	go func() {
		code = m.Run()
		close(done)
	}()
	webpdf.ServeMainThread(done)
	os.Exit(code)
}

const root = "../.."

// Everything here is invented. Nothing is printed: a PDF file is written and measured.
var cheque = map[string]any{
	"payee":          "Greenleaf Gardening Services",
	"cheque_date":    "2026-11-12",
	"amount_words":   "Twelve Thousand Four Hundred Fifty Only",
	"amount_figures": "12,450/-",
	"crossing":       true,
	"strike_order":   false,
	"star_fill":      true,
	"test_pattern":   false,
}

func renderer() *Renderer { return &Renderer{Assets: os.DirFS(root)} }

func TestSubstitute(t *testing.T) {
	got, err := substitute("a $x ${y} $$ z", map[string]string{"x": "1", "y": "2"})
	if err != nil || got != "a 1 2 $ z" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := substitute("$nope", nil); err == nil || err.Error() != "the print template asks for an unknown value: nope" {
		t.Fatalf("got %v", err)
	}
}

func TestBuildHTMLEscapesTheData(t *testing.T) {
	cal, err := calibration.Load(filepath.Join(root, "cheque-calibration.json"))
	if err != nil {
		t.Fatal(err)
	}
	html, err := renderer().BuildHTML(cal, map[string]any{"payee": "</script><b>&"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "</script><b>&") {
		t.Fatal("the payee reached the page unescaped")
	}
	if !strings.Contains(html, "@page { size: 92mm 204mm; margin: 0; }") {
		t.Fatal("the page size is not declared")
	}
}

func TestChequeIsOneExactPage(t *testing.T) {
	if !webpdf.Available {
		t.Skip("no renderer on this system")
	}
	cal, err := calibration.Load(filepath.Join(root, "cheque-calibration.json"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "cheque.pdf")
	result, err := renderer().RenderPDF(cal, cheque, out, false)
	if err != nil {
		t.Fatal(err)
	}
	// WebKit (the Mac) gives the page exactly. Chromium's (Edge, on Windows)
	// is 92.12 x 203.88, as the recordings made with Chrome show; the app's
	// own check allows PageToleranceMM.
	w, h := result.AsDict().PageWMM, result.AsDict().PageHMM
	exact := w == 92 && h == 204
	if runtime.GOOS == "windows" {
		exact = math.Abs(w-92) <= PageToleranceMM && math.Abs(h-204) <= PageToleranceMM
	}
	if result.Pages != 1 || !exact {
		t.Fatalf("got %+v", result.AsDict())
	}
	if keep := os.Getenv("BANYAN_KEEP_RENDER"); keep != "" {
		data, _ := os.ReadFile(out)
		_ = os.WriteFile(filepath.Join(keep, "cheque.pdf"), data, 0o644)
	}
}

func TestAWrongSizedPageIsRefused(t *testing.T) {
	cal, err := calibration.Load(filepath.Join(root, "cheque-calibration.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := renderer()
	r.Engine = func(_, pdf string, _ webpdf.Page) error {
		return os.WriteFile(pdf, []byte("%PDF-1.4\n/MediaBox [0 0 595 842]\n%%EOF\n"), 0o644)
	}
	_, err = r.RenderPDF(cal, cheque, filepath.Join(t.TempDir(), "x.pdf"), false)
	want := "rendered page is 209.9 x 297.0mm but must be 92 x 204mm — not safe to print"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
}

func TestReportRenders(t *testing.T) {
	if !webpdf.Available {
		t.Skip("no renderer on this system")
	}
	var fixture struct {
		Cases []struct {
			Rows     []reports.ReportChequeRow `json:"rows"`
			Entities []reports.ReportEntityRow `json:"entities"`
			Runs     []struct {
				Today string `json:"today"`
			} `json:"runs"`
		} `json:"cases"`
	}
	data, err := os.ReadFile(filepath.Join(root, "tests/golden/reports.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	// The invented register with the most cheques.
	best := 0
	for i, c := range fixture.Cases {
		if len(c.Rows) > len(fixture.Cases[best].Rows) {
			best = i
		}
	}
	c := fixture.Cases[best]
	report, err := reports.Monthly(c.Rows, c.Entities, nil, nil, c.Runs[0].Today)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "report.pdf")
	if _, err := renderer().RenderReport(report, out, time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	w, h, pages, err := ReadPageBox(out)
	if err != nil || pages < 1 || w < 209.5 || w > 210.5 || h < 296.5 || h > 297.5 {
		t.Fatalf("got %.1f x %.1f, %d pages, %v", w, h, pages, err)
	}
	if keep := os.Getenv("BANYAN_KEEP_RENDER"); keep != "" {
		data, _ := os.ReadFile(out)
		_ = os.WriteFile(filepath.Join(keep, "report.pdf"), data, 0o644)
	}
}

// An invented year: the register from the recordings with the most cheques,
// and invented income beside it.
func inventedYear(t *testing.T) *YearReport {
	t.Helper()
	var fixture struct {
		Cases []struct {
			Rows     []reports.ReportChequeRow `json:"rows"`
			Entities []reports.ReportEntityRow `json:"entities"`
			Runs     []struct {
				Today string `json:"today"`
			} `json:"runs"`
		} `json:"cases"`
	}
	data, err := os.ReadFile(filepath.Join(root, "tests/golden/reports.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	best := 0
	for i, c := range fixture.Cases {
		if len(c.Rows) > len(fixture.Cases[best].Rows) {
			best = i
		}
	}
	c := fixture.Cases[best]
	today := c.Runs[0].Today
	fy, err := reports.FyOf(today)
	if err != nil {
		t.Fatal(err)
	}
	year, err := reports.Build(c.Rows, c.Entities, fy, nil, today)
	if err != nil {
		t.Fatal(err)
	}
	return &YearReport{Year: year, Period: year, Income: &YearIncome{
		StartLabel: "Q4 FY 2025–26", StartPaise: 9_00_000_00, Elapsed: 0.4,
		Rows: []IncomeRow{
			{Fy: fy, Quarter: 1, Label: "Q1", Income: 4_00_000_00, IncomeIn: 4_00_000_00, Expense: 3_10_000_00, ExpenseIn: 3_10_000_00, Net: 90_000_00, Balance: 9_90_000_00},
			{Fy: fy, Quarter: 2, Label: "Q2", Income: 4_00_000_00, IncomeIn: 4_00_000_00, Expense: 5_20_000_00, ExpenseIn: 5_20_000_00, Net: -1_20_000_00, Balance: 8_70_000_00},
			{Fy: fy, Quarter: 3, Label: "Q3", Current: true, Income: 4_00_000_00, IncomeIn: 1_50_000_00, IncomeProjected: true,
				Expense: 4_15_000_00, ExpenseIn: 2_00_000_00, ExpenseProjected: true, Net: -15_000_00, Balance: 8_55_000_00},
			{Fy: fy, Quarter: 4, Label: "Q4", Future: true, Income: 4_00_000_00, IncomeProjected: true,
				Expense: 4_15_000_00, ExpenseProjected: true, Net: -15_000_00, Balance: 8_40_000_00},
		},
		Fund: &FundYear{Fy: fy, Label: reports.FyLabel(fy), Opening: 60_00_000_00, Income: 16_00_000_00, Expense: 16_60_000_00,
			Net: -60_000_00, Closing: 59_40_000_00, Projected: true},
	}}
}

func TestYearReportPage(t *testing.T) {
	y := inventedYear(t)
	y.Year.Categories[0].Category = `<b>Staff & "wages"</b>`
	at := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	engine, err := renderer().BuildYearHTML(y, at, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(engine, `<b>Staff`) || !strings.Contains(engine, `&lt;b&gt;Staff &amp; &quot;wages&quot;&lt;/b&gt;`) {
		t.Error("a category reached the page unescaped")
	}
	// The app's engine is handed the sheet; a second declaration, or a print dialog, has no place in its copy.
	if strings.Contains(engine, "@page") || strings.Contains(engine, "<script") {
		t.Error("the engine's copy declares a sheet or runs a script")
	}
	for _, text := range []string{"Year report · generated 05 Dec 2026", "By category", "Month by month", "Income and expense",
		"expense runs ₹0.6 lakh over income (projected)", "1% of the ₹60.0 lakh accumulated fund used, leaving ₹59.4 lakh",
		"projected · ₹1,50,000 in", "Who was paid", "<svg"} {
		if !strings.Contains(engine, text) {
			t.Errorf("the page does not say %q", text)
		}
	}
	browser, err := renderer().BuildYearHTML(y, at, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(browser, "@page{size:A4;margin:16mm 15mm 18mm 15mm}") || !strings.Contains(browser, "print()") {
		t.Error("the browser's copy does not declare its sheet and print")
	}
	// Without a starting balance there is no income to show, and the rest stands.
	y.Income = nil
	plain, err := renderer().BuildYearHTML(y, at, false)
	if err != nil || strings.Contains(plain, "Income and expense") || !strings.Contains(plain, "Who was paid") {
		t.Errorf("without income: %v", err)
	}
}

func TestYearReportRenders(t *testing.T) {
	if !webpdf.Available {
		t.Skip("no renderer on this system")
	}
	out := filepath.Join(t.TempDir(), "year.pdf")
	if _, err := renderer().RenderYear(inventedYear(t), out, time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	w, h, pages, err := ReadPageBox(out)
	if err != nil || pages < 1 || w < 209.5 || w > 210.5 || h < 296.5 || h > 297.5 {
		t.Fatalf("got %.1f x %.1f, %d pages, %v", w, h, pages, err)
	}
	if keep := os.Getenv("BANYAN_KEEP_RENDER"); keep != "" {
		data, _ := os.ReadFile(out)
		_ = os.WriteFile(filepath.Join(keep, "year.pdf"), data, 0o644)
	}
}

// One page per field, each with that field alone, and the whole cheque. With
// BANYAN_KEEP_RENDER set they are kept there, so a run on another system can
// measure its own renderer against these field by field (the Windows build
// is checked against the Mac's this way).
var probes = map[string]map[string]any{
	"date":     {"cheque_date": "2026-08-12"},
	"payee":    {"payee": "Wjgqy Wjgqy Wjgqy"},
	"words":    {"amount_words": "WJGQY WJGQY"},
	"amount":   {"amount_figures": "1,00,000.73/-"},
	"crossing": {"crossing": true},
	"cheque":   cheque,
}

func TestKeepProbes(t *testing.T) {
	keep := os.Getenv("BANYAN_KEEP_RENDER")
	if keep == "" {
		t.Skip("BANYAN_KEEP_RENDER is not set")
	}
	if !webpdf.Available {
		t.Skip("no renderer on this system")
	}
	cal, err := calibration.Load(filepath.Join(root, "cheque-calibration.json"))
	if err != nil {
		t.Fatal(err)
	}
	for name, fields := range probes {
		page := map[string]any{
			"payee": "", "cheque_date": "", "amount_words": "", "amount_figures": "",
			"crossing": false, "strike_order": false, "star_fill": false, "test_pattern": false,
		}
		for k, v := range fields {
			page[k] = v
		}
		if _, err := renderer().RenderPDF(cal, page, filepath.Join(keep, "probe-"+name+".pdf"), false); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
