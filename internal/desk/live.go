package desk

import (
	"bytes"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/satiyap/banyan/internal/printing"
)

// The page learns what changed outside its own actions (the printer switched
// on or off, the calibration file edited, the register written by a sync or
// another window, the date turning over) by waiting on /api/live: the request
// is answered as soon as something changes, or after liveWait with nothing new.
// A long poll rather than a stream, because it is an ordinary request and
// survives any transport between the window and the desk.
//
// The checks run only while a page is waiting. A watcher starts with the first
// wait and stops once nobody has waited for liveLinger, so an idle or closed
// window costs nothing. The printer probe is the expensive check (a second or
// two of lpstat and a network probe) and runs at most every printerEvery; the
// rest are a stat of two files and the date, every liveTick.
var (
	liveWait     = 25 * time.Second
	liveTick     = 2 * time.Second
	liveLinger   = 60 * time.Second
	printerEvery = 30 * time.Second
)

type liveState struct {
	mu sync.Mutex
	// Moves on with every change; a page that sends the current one waits.
	token   int64
	changed chan struct{}

	health      obj
	healthJSON  []byte
	printers    []printing.Printer
	probedAt    time.Time
	calibration string
	register    string
	day         string

	lastWait time.Time
	watching bool
}

// bump records a change and wakes every waiting page. Hold mu.
func (l *liveState) bump() {
	l.token++
	if l.changed != nil {
		close(l.changed)
	}
	l.changed = make(chan struct{})
}

func (a *App) liveRoute(rq *req) (*response, error) {
	since := rq.queryInt("since", optionalInt)
	if err := rq.check(); err != nil {
		return nil, err
	}
	l := &a.live
	l.mu.Lock()
	l.lastWait = time.Now()
	if !l.watching {
		l.watching = true
		go a.liveWatch()
	}
	l.mu.Unlock()
	a.liveCheap()

	l.mu.Lock()
	if since != nil && *since == l.token {
		if l.changed == nil {
			l.changed = make(chan struct{})
		}
		wake := l.changed
		l.mu.Unlock()
		timer := time.NewTimer(liveWait)
		select {
		case <-wake:
		case <-timer.C:
		case <-rq.raw.Context().Done():
		case <-a.stop:
		}
		timer.Stop()
		l.mu.Lock()
	}
	var health any
	if l.health != nil {
		health = l.health
	}
	body := obj{
		{"token", l.token},
		{"health", health},
		{"calibration", l.calibration},
		{"register", l.register},
		{"day", l.day},
	}
	l.mu.Unlock()
	return ok(body)
}

// liveWatch keeps the checks going while pages are waiting.
func (a *App) liveWatch() {
	ticker := time.NewTicker(liveTick)
	defer ticker.Stop()
	for {
		a.liveCheap()
		l := &a.live
		l.mu.Lock()
		if time.Since(l.lastWait) > liveLinger {
			l.watching = false
			l.mu.Unlock()
			return
		}
		probe := time.Since(l.probedAt) >= printerEvery
		l.mu.Unlock()
		if probe {
			a.liveProbe()
		}
		select {
		case <-ticker.C:
		case <-a.stop:
			l.mu.Lock()
			l.watching = false
			l.mu.Unlock()
			return
		}
	}
}

// liveProbe asks the print system and each printer, as /api/health does.
func (a *App) liveProbe() {
	printers := listPrinters(true)
	body, err := a.healthBody(printers)
	if err != nil {
		return
	}
	a.liveHealth(body, printers)
}

// liveHealth keeps a health answer, and tells waiting pages if it differs
// from the last one.
func (a *App) liveHealth(body obj, printers []printing.Printer) {
	encoded, err := encodeJSON(body)
	if err != nil {
		return
	}
	l := &a.live
	l.mu.Lock()
	defer l.mu.Unlock()
	l.probedAt = time.Now()
	l.printers = printers
	if bytes.Equal(encoded, l.healthJSON) {
		return
	}
	l.health, l.healthJSON = body, encoded
	l.bump()
}

// liveCheap runs the checks that cost a stat: the calibration file (re-read
// when it changed, as every request does), the register file and the date.
func (a *App) liveCheap() {
	_, _ = a.calibration()
	a.calMu.Lock()
	calStamp := a.calMtime.Format(time.RFC3339Nano) + "|" + a.calError
	a.calMu.Unlock()
	register := fileStamp(a.cfg.DBPath) + "|" + fileStamp(a.cfg.DBPath+"-wal")
	day := a.today()

	l := &a.live
	l.mu.Lock()
	calChanged := l.calibration != calStamp
	changed := calChanged || l.register != register || l.day != day
	l.calibration, l.register, l.day = calStamp, register, day
	printers, probed := l.printers, !l.probedAt.IsZero()
	if changed {
		l.bump()
	}
	l.mu.Unlock()
	// The health answer carries the calibration's version and error: redo it
	// with the printers already known, without asking them again.
	if calChanged && probed {
		if body, err := a.healthBody(printers); err == nil {
			encoded, _ := encodeJSON(body)
			l.mu.Lock()
			if !bytes.Equal(encoded, l.healthJSON) {
				l.health, l.healthJSON = body, encoded
				l.bump()
			}
			l.mu.Unlock()
		}
	}
}

// fileStamp changes whenever the file is written: its size and modification time.
func fileStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return strconv.FormatInt(info.Size(), 10) + "@" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}
