package desk

import (
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satiyap/banyan/internal/db"
	"github.com/satiyap/banyan/internal/printing"
)

// liveTimings makes the watcher quick for a test and puts the real ones back.
func liveTimings(t *testing.T) {
	t.Helper()
	wait, tick, linger, every, list := liveWait, liveTick, liveLinger, printerEvery, listPrinters
	liveWait, liveTick, liveLinger, printerEvery = 3*time.Second, 20*time.Millisecond, 300*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { liveWait, liveTick, liveLinger, printerEvery, listPrinters = wait, tick, linger, every, list })
}

// stopLive closes the app when the test ends and waits for its watcher to
// finish, before liveTimings puts the real timings back.
func stopLive(t *testing.T, app *App) {
	t.Helper()
	t.Cleanup(func() {
		app.Close()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			app.live.mu.Lock()
			watching := app.live.watching
			app.live.mu.Unlock()
			if !watching {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Error("the watcher did not stop after Close")
	})
}

// An invented queue, online or not.
func invented(online bool) []printing.Printer {
	return []printing.Printer{{Name: "Invented_Test_Queue", IsDefault: true, Online: &online}}
}

type liveAnswer struct {
	token  int64
	health obj
	cal    string
	reg    string
}

func pollLive(t *testing.T, app *App, since *int64) liveAnswer {
	t.Helper()
	path := "/api/live"
	if since != nil {
		path += "?since=" + strconv.FormatInt(*since, 10)
	}
	res := get(app, path)
	if res.Code != 200 {
		t.Fatalf("%s answered %d: %s", path, res.Code, res.Body.String())
	}
	body := parse(t, res.Body.String()).(obj)
	out := liveAnswer{cal: body.text("calibration"), reg: body.text("register")}
	for _, p := range body {
		switch p.K {
		case "token":
			n, _ := p.V.(float64)
			out.token = int64(n)
		case "health":
			out.health, _ = p.V.(obj)
		}
	}
	return out
}

// pollUntil waits on /api/live until done says the answer is the one wanted.
func pollUntil(t *testing.T, app *App, from liveAnswer, done func(liveAnswer) bool) liveAnswer {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	last := from
	for time.Now().Before(deadline) {
		last = pollLive(t, app, &last.token)
		if done(last) {
			return last
		}
	}
	t.Fatalf("no answer of the kind wanted within 5s; last %+v", last)
	return last
}

func printerOnline(health obj) string {
	for _, p := range health {
		if p.K != "printing" {
			continue
		}
		for _, q := range p.V.(obj) {
			if q.K == "printers" {
				if list, _ := q.V.([]any); len(list) > 0 {
					for _, f := range list[0].(obj) {
						if f.K == "online" {
							return stringifyAny(f.V)
						}
					}
				}
			}
		}
	}
	return "none"
}

func stringifyAny(v any) string {
	b, _ := encodeJSON(v)
	return string(b)
}

func TestLiveAnswersAtOnceWithoutAToken(t *testing.T) {
	liveTimings(t)
	listPrinters = func(bool) []printing.Printer { return invented(true) }
	app := newApp(t, configFor(t, t.TempDir()), Options{})
	stopLive(t, app)
	started := time.Now()
	first := pollLive(t, app, nil)
	if time.Since(started) > time.Second {
		t.Fatalf("a first wait should answer at once, took %v", time.Since(started))
	}
	if first.token == 0 || first.reg == "" || first.cal == "" {
		t.Fatalf("first answer is missing its stamps: %+v", first)
	}
}

func TestLiveWakesOnARegisterWrite(t *testing.T) {
	liveTimings(t)
	listPrinters = func(bool) []printing.Printer { return invented(true) }
	app := newApp(t, configFor(t, t.TempDir()), Options{})
	stopLive(t, app)
	first := pollLive(t, app, nil)
	// Let the first printer probe land, so the next change is the write.
	first = pollUntil(t, app, first, func(a liveAnswer) bool { return a.health != nil })

	go func() {
		time.Sleep(100 * time.Millisecond)
		if err := app.db.AddEvent("test", "an invented event", db.EventOptions{Subject: "test"}); err != nil {
			t.Error(err)
		}
	}()
	next := pollUntil(t, app, first, func(a liveAnswer) bool { return a.reg != first.reg })
	if next.token <= first.token {
		t.Fatalf("the token did not move: %d then %d", first.token, next.token)
	}
}

func TestLiveWaitsWhenNothingChanges(t *testing.T) {
	liveTimings(t)
	liveWait = 300 * time.Millisecond
	listPrinters = func(bool) []printing.Printer { return invented(true) }
	app := newApp(t, configFor(t, t.TempDir()), Options{})
	stopLive(t, app)
	settled := pollUntil(t, app, pollLive(t, app, nil), func(a liveAnswer) bool { return a.health != nil })
	started := time.Now()
	again := pollLive(t, app, &settled.token)
	if waited := time.Since(started); waited < 250*time.Millisecond {
		t.Fatalf("a wait with the current token answered after %v, before anything changed", waited)
	}
	if again.token != settled.token {
		t.Fatalf("nothing changed, yet the token moved: %d then %d", settled.token, again.token)
	}
}

func TestLiveTellsAPrinterSwitchedOff(t *testing.T) {
	liveTimings(t)
	var off atomic.Bool
	listPrinters = func(bool) []printing.Printer { return invented(!off.Load()) }
	app := newApp(t, configFor(t, t.TempDir()), Options{})
	stopLive(t, app)
	on := pollUntil(t, app, pollLive(t, app, nil), func(a liveAnswer) bool { return printerOnline(a.health) == "true" })
	off.Store(true)
	pollUntil(t, app, on, func(a liveAnswer) bool { return printerOnline(a.health) == "false" })
}

func TestLiveTellsACalibrationEdit(t *testing.T) {
	liveTimings(t)
	listPrinters = func(bool) []printing.Printer { return invented(true) }
	cfg := configFor(t, t.TempDir())
	app := newApp(t, cfg, Options{})
	stopLive(t, app)
	first := pollLive(t, app, nil)
	go func() {
		time.Sleep(100 * time.Millisecond)
		later := time.Now().Add(time.Minute)
		if err := os.Chtimes(cfg.CalPath, later, later); err != nil {
			t.Error(err)
		}
	}()
	pollUntil(t, app, first, func(a liveAnswer) bool { return a.cal != first.cal })
}

func TestLiveWatcherStopsWhenNobodyWaits(t *testing.T) {
	liveTimings(t)
	var probes atomic.Int64
	listPrinters = func(bool) []printing.Printer { probes.Add(1); return invented(true) }
	app := newApp(t, configFor(t, t.TempDir()), Options{})
	stopLive(t, app)
	pollLive(t, app, nil)
	time.Sleep(liveLinger + 200*time.Millisecond)
	app.live.mu.Lock()
	watching := app.live.watching
	app.live.mu.Unlock()
	if watching {
		t.Fatal("the watcher is still running with nobody waiting")
	}
	settled := probes.Load()
	time.Sleep(300 * time.Millisecond)
	if probes.Load() != settled {
		t.Fatalf("the printer was asked %d more times with nobody waiting", probes.Load()-settled)
	}
}
