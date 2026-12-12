const $ = s => document.querySelector(s);
// Full-screen overlay while saving (slow devices take a few seconds).
const busy = t => { $('#busytext').textContent = t; $('#busylink').hidden = true; $('#busy').hidden = false; };
const signedOut = () => {
  $('#busytext').textContent = 'Password saved. You are signed out and will be asked to sign in with the new password.';
  $('#busylink').hidden = false;
  setTimeout(() => { location.href = '/'; }, 4000);
};
(async () => {
  const c = await (await fetch('/api/config')).json();
  if (c.password_default) {
    // First setup: one form, one button, password required.
    $('#defpw').hidden = false; $('#init').hidden = false;
    $('#init').timezone.value = c.timezone || 'Europe/Berlin';
    return;
  }
  $('#s').hidden = false; $('#p').hidden = false;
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
