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
  startChecks();
}

/* A printer gets switched on and off, the calibration file gets edited and
   the register changes (a sync, another window) while the page stays open.
   Checked every 30s while someone is using the desk; once nobody has touched
   it for two minutes the gap doubles up to ten minutes, and nothing is asked
   while the window is hidden. Coming back after a lull checks at once. */
const Checks = { base: 30000, max: 600000, idleAfter: 120000, delay: 30000, last: 0, timer: null, running: false };

async function checkNow() {
  if (Checks.running) return;
  Checks.running = true;
  Checks.last = Date.now();
  try { await Promise.all([loadHealth(), loadCalibration(), loadDesk({ background: true })]); }
  finally { Checks.running = false; }
}

function scheduleCheck() {
  clearTimeout(Checks.timer);
  Checks.timer = setTimeout(async () => {
    Checks.timer = null;
    if (document.hidden) return;          // picked up again when the window shows
    const idle = Date.now() - Activity.last > Checks.idleAfter;
    Checks.delay = idle ? Math.min(Checks.delay * 2, Checks.max) : Checks.base;
    await checkNow();
    scheduleCheck();
  }, Checks.delay);
}

function wakeChecks() {
  if (document.hidden) return;
  const stale = Date.now() - Checks.last >= Checks.base;
  if (Checks.delay === Checks.base && Checks.timer && !stale) return;
  Checks.delay = Checks.base;
  if (stale) checkNow();
  scheduleCheck();
}

function startChecks() {
  Checks.last = Date.now();               // boot has just loaded everything
  scheduleCheck();
  Activity.wake.push(wakeChecks);
  window.addEventListener('focus', wakeChecks);
  document.addEventListener('visibilitychange', wakeChecks);
}

boot();
