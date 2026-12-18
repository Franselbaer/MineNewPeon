const $ = s => document.querySelector(s);
// Full-screen overlay while saving (slow devices take a few seconds).
// Running clock in the overlay during an update: red for the first two minutes, then green.
let clockTimer = null;
let clockT0 = 0, clockGrey = false;
// The clock is grey while the update is downloaded and written (nothing to wait for yet). When the device
// restarts it starts again from 0: red while the restart is still running, green when it should be back.
const startClock = () => {
  const el = $('#busyclock');
  clockT0 = Date.now(); clockGrey = true;
  el.hidden = false;
  const tick = () => {
    const s = Math.floor((Date.now() - clockT0) / 1000);
    el.textContent = Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0');
    el.className = 'clock ' + (clockGrey ? 'grey' : s < 120 ? 'red' : 'green');
  };
  clearInterval(clockTimer); tick(); clockTimer = setInterval(tick, 1000);
};
const restartClock = () => { clockT0 = Date.now(); clockGrey = false; };
const stopClock = () => { clearInterval(clockTimer); $('#busyclock').hidden = true; };
const busy = t => { $('#busytext').textContent = t; $('#busylink').hidden = true; $('#busy').hidden = false; stopClock(); };
const signedOut = () => {
  $('#busytext').textContent = 'Password saved. You are signed out and will be asked to sign in with the new password.';
  $('#busylink').hidden = false;
  setTimeout(() => { location.href = '/'; }, 4000);
};
(async () => {
  const c = await (await fetch('/api/config')).json();
  if (c.password_default) {
    // First setup: one form, one button, password required.
    $('#defpw').hidden = false; $('#init').hidden = false; $('#initrestore').hidden = false;
    $('#init').timezone.value = c.timezone || 'Europe/Berlin';
    return;
  }
  $('#s').hidden = false; $('#l').hidden = false; loadSyslog(); $('#p').hidden = false; $('#b').hidden = false; $('#u').hidden = false; checkUpdate();
  const f = $('#s'); f.timezone.value = c.timezone || ''; f.expected_devices.value = c.expected_devices || 0; f.expected_mhs.value = c.expected_mhs || 0;
})();
async function sendPassword(f, msg) {
  busy('Saving...');
  try {
    const r = await fetch('/api/password', { method: 'POST', body: JSON.stringify({ password: f.password.value, repeat: f.repeat.value, timezone: f.timezone ? f.timezone.value : '' }) });
    if (!r.ok) { $('#busy').hidden = true; msg.textContent = await r.text(); return; }
    signedOut();
  } catch (err) { $('#busy').hidden = true; msg.textContent = String(err); }
}
$('#init').onsubmit = e => { e.preventDefault(); sendPassword(e.target, $('#msg0')); };
$('#p').onsubmit = e => { e.preventDefault(); sendPassword(e.target, $('#msg2')); };
$('#s').onsubmit = async e => { e.preventDefault(); const f = e.target; busy('Saving...');
  try {
    const r = await fetch('/api/settings', { method: 'POST', body: JSON.stringify({ timezone: f.timezone.value, expected_devices: +f.expected_devices.value, expected_mhs: +f.expected_mhs.value }) });
    $('#msg1').textContent = r.ok ? 'Saved' : await r.text();
  } finally { $('#busy').hidden = true; } };

// Remote syslog host.
const syslogStates = { off: 'Off.', sending: 'Sending.', waiting: 'Waiting for the first line.', error: 'Error.' };
async function loadSyslog() {
  const r = await fetch('/api/syslog');
  if (!r.ok) { $('#l').hidden = true; return; }
  const c = await r.json(), f = $('#l');
  f.enabled.checked = c.enabled; f.host.value = c.host || ''; f.port.value = c.port || 514; f.proto.value = c.proto || 'udp'; f.shares.checked = c.shares; f.name.value = c.name || '';
  const st = c.status;
  let t = syslogStates[st.state] || st.state;
  if (st.state !== 'off') t += ' ' + st.target + ': ' + st.sent + ' lines sent' + (st.dropped ? ', ' + st.dropped + ' dropped' : '') + '.';
  if (st.last_error) t += ' Last error: ' + st.last_error;
  $('#lstatus').textContent = t;
}
$('#l').onsubmit = async e => { e.preventDefault(); const f = e.target; busy('Saving...');
  try {
    const r = await fetch('/api/syslog', { method: 'POST', body: JSON.stringify({ enabled: f.enabled.checked, host: f.host.value, port: +f.port.value, proto: f.proto.value, shares: f.shares.checked, name: f.name.value }) });
    $('#msg4').textContent = r.ok ? 'Saved' : await r.text();
    if (r.ok) setTimeout(loadSyslog, 1500); // the first lines go out within a moment
  } finally { $('#busy').hidden = true; } };

// Backup: the download is a plain link. Restoring sends the file; when the backup carries a password the browser has to sign in again.
async function restoreBackup(input, msg) {
  const file = input.files[0];
  if (!file) { msg.textContent = 'Choose the backup file first.'; return; }
  busy('Restoring...');
  try {
    const r = await fetch('/api/backup', { method: 'POST', body: await file.text() });
    if (!r.ok) { $('#busy').hidden = true; msg.textContent = await r.text(); return; }
    const j = await r.json();
    if (j.password_restored) {
      $('#busytext').textContent = 'Settings restored. Sign in with the password of the backup.'; $('#busylink').hidden = false;
      setTimeout(() => { location.href = '/'; }, 4000);
      return;
    }
    location.reload();
  } catch (err) { $('#busy').hidden = true; msg.textContent = String(err); }
}
$('#irestore').onclick = () => restoreBackup($('#ifile'), $('#imsg'));
$('#brestore').onclick = () => restoreBackup($('#bfile'), $('#bmsg'));

// Software update: replaces only the boot configuration, settings and passwords stay.
const stateText = { loading: 'Downloading the update...', verifying: 'Checking the update...', writing: 'Writing the update...', restarting: 'The device is restarting.' };
async function checkUpdate() {
  try {
    const r = await fetch('/api/update');
    if (!r.ok) { $('#u').hidden = true; return; }
    const u = await r.json();
    const info = $('#uinfo'), btn = $('#ubtn');
    btn.hidden = true; $('#unotes').hidden = true; $('#ubreak').hidden = true; renderBeta(u); renderVersions(u); renderNewImage(u); renderSlot(u);
    if (!u.supported) { info.textContent = 'Version ' + u.current + '. ' + (u.reason || 'Updates are not available here.'); return; }
    if (u.error) { info.textContent = 'Version ' + u.current + '. Could not check for updates: ' + u.error; return; }
    if (!u.available) { info.textContent = 'Version ' + u.current + '. You are up to date.'; return; }
    info.textContent = 'Version ' + u.current + ' is installed. ' + u.latest + (isPre(u.latest) ? ' (beta, for testing)' : '') + ' is available. Your settings, password and pools stay.' + (u.sig_enforced ? '' : ' Note: this update cannot be checked against a signature yet, only against its checksum.');
    if (u.notes) { $('#unotes').textContent = u.notes; $('#unotes').hidden = false; }
    const breaking = u.breaking || [];
    fillList($('#ubreaklist'), breaking); $('#ubreak').hidden = breaking.length === 0; $('#uack').checked = false;
    btn.hidden = false; btn.textContent = 'Install ' + u.latest; btn.dataset.armed = '';
    btn.onclick = () => {
      if (breaking.length && !$('#uack').checked) { $('#umsg').textContent = 'Please read the breaking changes and tick the box first.'; return; }
      if (!btn.dataset.armed) { btn.dataset.armed = '1'; btn.textContent = 'Click again: install ' + u.latest + ' and restart the device'; return; }
      startUpdate(u.latest, true, breaking.length > 0);
    };
  } catch (e) { $('#uinfo').textContent = 'Could not check for updates: ' + e; }
}
const isPre = t => /-(beta|rc)\.\d+$/.test(t);
// The beta switch: saves the setting on the device and asks for the releases again.
function renderBeta(u) {
  const c = $('#ubeta');
  c.checked = !!u.beta; $('#ubetanote').hidden = !u.beta;
  c.onchange = async () => {
    c.disabled = true; $('#ubetamsg').textContent = '';
    try {
      const r = await fetch('/api/update/beta', { method: 'POST', body: JSON.stringify({ enabled: c.checked }) });
      if (!r.ok) throw new Error(await r.text());
    } catch (e) { $('#ubetamsg').textContent = 'Could not save: ' + e.message; c.checked = !c.checked; c.disabled = false; return; }
    c.disabled = false; $('#uinfo').textContent = 'Checking...'; checkUpdate();
  };
}
// A/B boot: which slot runs and what the last slot switch did.
function renderSlot(u) {
  const el = $('#uslot'), sl = u.slot;
  el.hidden = !sl || !u.supported;
  if (el.hidden) return;
  const names = { 1: 'A (partition 1)', 2: 'B (partition 2)' };
  let t;
  if (!sl.enabled) t = 'A/B boot is not available on this system' + (sl.reason ? ' (' + sl.reason + ')' : '') + '. Updates replace the overlay in place.';
  else t = 'A/B boot: slot ' + (names[sl.active] || sl.active) + ' is running' + (sl.trial ? ', this is a trial boot that commits itself once the system is healthy' : '') + '. An update is written into the other slot and tried once; if the new system does not come up, restart the device and it returns to this one.';
  if (sl.last) {
    const l = sl.last;
    t += ' Last switch: ' + l.tag + ', ' + ({ committed: 'worked', failed: 'did not work', trial: 'trial boot started' }[l.phase] || l.phase) + (l.message ? ' (' + l.message + ')' : '') + '.';
  }
  el.textContent = t;
}
function fillList(ul, items) {
  ul.textContent = '';
  items.forEach(t => { const li = document.createElement('li'); li.textContent = t; ul.appendChild(li); });
}
// A newer release that cannot be installed as an update because the base system changed.
function renderNewImage(u) {
  const n = u.new_image, box = $('#unew');
  box.hidden = !n;
  if (!n) return;
  $('#unewtext').textContent = n.tag + ' is available, but it needs a new image: the base system changed, so the update cannot be installed from here. ' +
    'Download the backup, write the new image to the boot medium, and restore the backup in the first-start page. The running system keeps working until then.';
  fillList($('#unewlist'), n.breaking || []);
}
// Last releases (newest first) with a button to install or go back. Text only, no HTML from release notes.
function renderVersions(u) {
  const list = $('#uverlist'); list.textContent = '';
  // the version offered by the main button is not listed a second time
  const others = (u.versions || []).filter(v => !v.current && !(u.available && v.tag === u.latest));
  $('#uvers').hidden = !u.supported || others.length === 0;
  others.forEach(v => {
    const li = document.createElement('li'), b = document.createElement('button');
    const back = !!v.older, br = v.breaking || [];
    if (br.length) { const n = document.createElement('div'); n.textContent = v.tag + ' has breaking changes: ' + br.join(' / '); li.appendChild(n); }
    b.type = 'button'; b.textContent = (back ? 'Go back to ' : 'Install ') + v.tag + (v.pre ? ' (beta)' : '');
    b.onclick = () => {
      if (!b.dataset.armed) { b.dataset.armed = '1'; b.textContent = 'Click again: ' + (back ? 'go back to ' : 'install ') + v.tag + ' and restart'; return; }
      startUpdate(v.tag, true, br.length > 0);
    };
    li.appendChild(b); list.appendChild(li);
  });
}
async function startUpdate(tag, explicit, ack) {
  busy('Starting the update...');
  try {
    const r = await fetch('/api/update/install', explicit ? { method: 'POST', body: JSON.stringify({ tag, ack: !!ack }) } : { method: 'POST' });
    if (!r.ok) { $('#busy').hidden = true; $('#umsg').textContent = await r.text(); return; }
  } catch (e) { $('#busy').hidden = true; $('#umsg').textContent = String(e); return; }
  pollUpdate(tag);
}

// The device uptime from the status page (seconds), or -1 if it cannot be read.
async function deviceUptime() {
  try {
    const r = await fetch('/api/status');
    if (!r.ok) return -1;
    const v = (await r.json()).system;
    return v && typeof v.uptime_secs === 'number' ? v.uptime_secs : -1;
  } catch { return -1; }
}

// Follows an update. The dialog measures instead of guessing: "Rebooting" starts when the device reports the restart,
// "down" when it stops answering, and the restart counts as done only when it answers again with a smaller uptime than before.
function pollUpdate(tag) {
  let restarting = false, busy = false, pct = 0, down = false, failures = 0, before = -1, backChecks = 0;
  const bar = $('#busybar'), mb = n => Math.round(n / 1048576);
  startClock();
  deviceUptime().then(u => { before = u; });
  const finished = text => {
    $('#busytext').textContent = text; $('#busylink').hidden = true; stopClock(); bar.hidden = true;
    setTimeout(() => location.reload(), 1500);
  };
  const rebootText = () => {
    if (!down) return 'Rebooting... The device has been told to restart and is going down. Do not unplug it.';
    const late = Math.floor((Date.now() - clockT0) / 1000) > 360;
    return 'Rebooting... The device is down and starts the new system (' + tag + '). This takes about four to five minutes. This page continues by itself.' +
      (late ? ' It takes longer than usual. If it does not come back, unplug and plug it in again: it starts the previous system.' : '') +
      (failures > 25 ? ' Still no answer? The browser may block the page because of a new certificate: open this address in a new tab and accept it, then come back: ' + location.origin + '/' : '');
  };
  const poll = async () => {
    const ctl = new AbortController(), timer = setTimeout(() => ctl.abort(), 8000);
    try {
      const r = await fetch('/api/update', { signal: ctl.signal });
      clearTimeout(timer);
      if (r.status === 401) { finished('The device is back (sign in again). Reloading...'); return; }
      const u = await r.json();
      const st = u.status || {};
      if (st.state === 'error') { stopClock(); $('#busy').hidden = true; $('#umsg').textContent = 'Update failed: ' + st.message; return; }
      if (st.state === 'loading' || st.state === 'verifying' || st.state === 'writing') busy = true;
      // After the write the daemon is gone within seconds, so the poll often never sees "restarting". A fresh daemon
      // reports "idle", which after a running update can only mean that the device restarted.
      if (down || (st.state === 'idle' && (restarting || busy))) {
        // The device answers again. Proof of a reboot: its uptime is smaller than before.
        const now = await deviceUptime();
        if (now >= 0 && before >= 0 && now < before) { finished('Reboot done: the device is back after ' + Math.floor((Date.now() - clockT0) / 1000) + ' s (uptime ' + now + ' s). Reloading...'); return; }
        if (now < 0 || before < 0 || ++backChecks > 3) { finished('The device is back. Reloading...'); return; }
        $('#busytext').textContent = 'The device answers again but its uptime did not restart yet. Checking...';
      } else if (st.state === 'restarting') {
        if (!restarting) { restarting = true; restartClock(); }
        bar.hidden = true;
        $('#busytext').textContent = rebootText();
      } else if (st.state === 'loading' && st.total > 0 && st.done > 0) {
        pct = Math.min(100, Math.floor(st.done * 100 / st.total));
        bar.hidden = false; bar.value = pct;
        $('#busytext').textContent = 'Writing the new system into the second boot slot: ' + pct + ' % (' + mb(st.done) + ' of ' + mb(st.total) + ' MB). Do not unplug the device.';
      } else {
        bar.hidden = true;
        $('#busytext').textContent = (stateText[st.state] || 'Working...') + ' Do not unplug the device.';
      }
    } catch (e) {
      clearTimeout(timer);
      // No answer after the write reached 99 % or after "restarting": the device is going down (earlier failures are slow answers).
      if (restarting || pct >= 99) {
        if (!down) { down = true; restartClock(); }
        bar.hidden = true; // the clock starts at 0:00 when the device really goes down
        failures++;
        $('#busytext').textContent = rebootText();
      }
    }
    setTimeout(poll, 3000);
  };
  poll();
}
