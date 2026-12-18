/* Start the desk: calibration first (no geometry, no leaf), then everything
   the places read, then keep it fresh while the page stays open. */
'use strict';

function imageExists(src) {
  return new Promise(resolve => {
    const img = new Image();
    img.onload = () => resolve(true);
    img.onerror = () => resolve(false);
    img.src = src;
  });
}

async function boot() {
  hydrateIcons(document);
  State.tray = stored(TRAY_KEY, []);
  State.printer = stored('banyan.printer', '');
  $('#openCommand').addEventListener('click', openPalette);
  $('#printerChip').addEventListener('click', openHealth);
  $('#printerRefresh').addEventListener('click', recheckPrinter);
  $('#railPrinter').addEventListener('click', openHealth);

  State.photo = await imageExists('/static/leaf-photo.jpg');
  await loadCalibration();
  await Promise.all([loadHealth(), loadDesk()]);
  // Drafts saved by an older desk may carry no paise; price them for the dock.
  for (const d of State.tray) {
    if (d.amount_paise == null && d.amount) {
      const res = await composeFor(d);
      d.amount_paise = res.ok ? res.amount_paise : 0;
    }
  }
  // The person's own action redraws at once; a change the background check
  // found waits until they have stopped clicking and typing.
  on('desk', d => (d && d.background ? whenQuiet(rerender) : rerender()));
  on('tray', updateDock);
  window.addEventListener('hashchange', route);
  route();
  startLive();
}

/* A printer gets switched on and off, the calibration file gets edited and
   the register changes (a sync, another window) while the page stays open.
   The page waits on /api/live, which answers when one of them changes; the
   server does the checking, only while a page is waiting. The page stops
   waiting once nobody has touched it for five minutes or the window is
   hidden, and starts again when someone comes back: anything that changed
   meanwhile is in the first answer. */
const Live = { token: null, seen: null, running: false, ctrl: null, idleAfter: 300000, retry: 0 };

const pause = ms => new Promise(resolve => setTimeout(resolve, ms));

async function liveLoop() {
  if (Live.running) return;
  Live.running = true;
  try {
    while (!document.hidden && Date.now() - Activity.last < Live.idleAfter) {
      Live.ctrl = new AbortController();
      let answer;
      try {
        answer = await api('/api/live' + (Live.token == null ? '' : `?since=${Live.token}`), { signal: Live.ctrl.signal });
      } catch (err) {
        if (err.name === 'AbortError') break;
        // Refused (a reports-only app, an older desk): nothing to wait on here.
        if (err.status && err.status < 500) break;
        // A 5xx is the desk stumbling once, not refusing: keep waiting. No
        // answer at all means the server is down: say so. Either way, try
        // again later.
        if (!err.status && State.health) applyHealth(null);
        Live.retry = Math.min((Live.retry || 2500) * 2, 60000);
        await pause(Live.retry);
        continue;
      }
      Live.retry = 0;
      liveApply(answer);
    }
  } finally {
    Live.ctrl = null;
    Live.running = false;
  }
}

const deskInBackground = () => loadDesk({ background: true });

function liveApply(answer) {
  const before = Live.seen;
  Live.token = answer.token;
  Live.seen = answer;
  if (answer.health && JSON.stringify(answer.health) !== JSON.stringify(State.health)) applyHealth(answer.health);
  // The first answer only sets the marks: boot has just loaded everything.
  if (!before) return;
  if (answer.calibration !== before.calibration) loadCalibration();
  if (answer.register !== before.register || answer.day !== before.day) {
    whenQuiet(deskInBackground);
  }
}

function startLive() {
  Activity.wake.push(liveLoop);
  window.addEventListener('focus', liveLoop);
  window.addEventListener('online', liveLoop);
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) { if (Live.ctrl) Live.ctrl.abort(); } else liveLoop();
  });
  // A reload or a new version ends the wait itself, rather than leaving WebKit to cut it.
  window.addEventListener('pagehide', () => { if (Live.ctrl) Live.ctrl.abort(); });
  liveLoop();
}

boot();
