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
  $('#s').hidden = false; $('#p').hidden = false; $('#b').hidden = false; $('#u').hidden = false; checkUpdate();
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
    btn.hidden = true; $('#unotes').hidden = true; $('#ubreak').hidden = true; renderVersions(u); renderNewImage(u); renderSlot(u);
    if (!u.supported) { info.textContent = 'Version ' + u.current + '. ' + (u.reason || 'Updates are not available here.'); return; }
    if (u.error) { info.textContent = 'Version ' + u.current + '. Could not check for updates: ' + u.error; return; }
    if (!u.available) { info.textContent = 'Version ' + u.current + '. You are up to date.'; return; }
    info.textContent = 'Version ' + u.current + ' is installed. ' + u.latest + ' is available. Your settings, password and pools stay.' + (u.sig_enforced ? '' : ' Note: this update cannot be checked against a signature yet, only against its checksum.');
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
  const num = t => t.slice(1).split('.').map(Number);
  const older = t => { const a = num(t), b = num(u.current); for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return a[i] < b[i]; return false; };
  others.forEach(v => {
    const li = document.createElement('li'), b = document.createElement('button');
    const back = older(v.tag), br = v.breaking || [];
    if (br.length) { const n = document.createElement('div'); n.textContent = v.tag + ' has breaking changes: ' + br.join(' / '); li.appendChild(n); }
    b.type = 'button'; b.textContent = (back ? 'Go back to ' : 'Install ') + v.tag;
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

function pollUpdate(tag) {
  let restarting = false, down = false, failures = 0;
  startClock();
  // The device answers again after the restart: the daemon starts with the status "idle", which a running update never has.
  const finished = () => {
    $('#busytext').textContent = 'The device is back. Reloading...'; $('#busylink').hidden = true; stopClock();
    setTimeout(() => location.reload(), 1500);
  };
  const poll = async () => {
    const ctl = new AbortController(), timer = setTimeout(() => ctl.abort(), 8000);
    try {
      const r = await fetch('/api/update', { signal: ctl.signal });
      clearTimeout(timer);
      if (r.status === 401) { finished(); return; } // back, but the browser has to sign in again
      const u = await r.json();
      const st = u.status || {};
      if (st.state === 'error') { stopClock(); $('#busy').hidden = true; $('#umsg').textContent = 'Update failed: ' + st.message; return; }
      if (st.state === 'idle' || down) { finished(); return; }
      if (st.state === 'restarting' && !restarting) { restarting = true; restartClock(); }
      const bar = $('#busybar'), mb = n => Math.round(n / 1048576);
      if (st.state === 'loading' && st.total > 0 && st.done > 0) {
        const pct = Math.min(100, Math.floor(st.done * 100 / st.total));
        bar.hidden = false; bar.value = pct;
        $('#busytext').textContent = 'Writing the new system into the second boot slot: ' + pct + ' % (' + mb(st.done) + ' of ' + mb(st.total) + ' MB). Do not unplug the device.';
      } else {
        bar.hidden = true;
        $('#busytext').textContent = (stateText[st.state] || 'Working...') + ' Do not unplug the device.';
      }
    } catch (e) {
      clearTimeout(timer);
      if (restarting) {
        down = true; failures++;
        $('#busytext').textContent = 'The device restarts and installs ' + tag + '. This takes a few minutes. This page continues by itself.' +
          (failures > 25 ? ' Still no answer? The browser may block the page because of a new certificate: open this address in a new tab and accept it, then come back: ' + location.origin + '/' : '');
      }
    }
    setTimeout(poll, 3000);
  };
  poll();
}

// Install from an uploaded file (no download). Same checks and the same progress display as the normal update.
$('#uup').onclick = async () => {
  const file = $('#ufile').files[0];
  if (!file) { $('#umsg').textContent = 'Choose the update file first.'; return; }
  const fd = new FormData();
  if ($('#usums').files[0]) fd.append('sums', $('#usums').files[0]);
  if ($('#usig').files[0]) fd.append('sig', $('#usig').files[0]);
  fd.append('file', file); // the file goes last so that the checksum list and signature arrive first
  busy('Uploading...');
  try {
    const r = await fetch('/api/update/upload', { method: 'POST', body: fd });
    if (!r.ok) { $('#busy').hidden = true; $('#umsg').textContent = await r.text(); return; }
  } catch (e) { $('#busy').hidden = true; $('#umsg').textContent = String(e); return; }
  pollUpdate('the uploaded file');
};
