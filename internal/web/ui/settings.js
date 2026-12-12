const $ = s => document.querySelector(s);
(async () => {
  const c = await (await fetch('/api/config')).json();
  if (c.password_default) $('#defpw').hidden = false;
  const f = $('#s'); f.timezone.value = c.timezone || ''; f.expected_devices.value = c.expected_devices || 0; f.expected_mhs.value = c.expected_mhs || 0;
})();
// Full-screen overlay while saving (slow devices take a few seconds).
const busy = t => { $('#busytext').textContent = t; $('#busylink').hidden = true; $('#busy').hidden = false; };
$('#s').onsubmit = async e => { e.preventDefault(); const f = e.target; busy('Saving...');
  try {
    const r = await fetch('/api/settings', { method: 'POST', body: JSON.stringify({ timezone: f.timezone.value, expected_devices: +f.expected_devices.value, expected_mhs: +f.expected_mhs.value }) });
    $('#msg1').textContent = r.ok ? 'Saved' : await r.text();
  } finally { $('#busy').hidden = true; } };
$('#p').onsubmit = async e => { e.preventDefault(); const f = e.target; busy('Saving password...');
  try {
    const r = await fetch('/api/password', { method: 'POST', body: JSON.stringify({ password: f.password.value, repeat: f.repeat.value }) });
    if (!r.ok) { $('#busy').hidden = true; $('#msg2').textContent = await r.text(); return; }
    $('#busytext').textContent = 'Password saved. You are signed out and will be asked to sign in with the new password.';
    $('#busylink').hidden = false;
    setTimeout(() => { location.href = '/'; }, 4000);
  } catch (err) { $('#busy').hidden = true; $('#msg2').textContent = String(err); } };
