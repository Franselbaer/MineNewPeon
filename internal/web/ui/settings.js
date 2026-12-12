const $ = s => document.querySelector(s);
(async () => {
  const c = await (await fetch('/api/config')).json();
  if (c.password_default) $('#defpw').hidden = false;
  const f = $('#s'); f.timezone.value = c.timezone || ''; f.expected_devices.value = c.expected_devices || 0; f.expected_mhs.value = c.expected_mhs || 0;
})();
$('#s').onsubmit = async e => { e.preventDefault(); const f = e.target;
  const r = await fetch('/api/settings', { method: 'POST', body: JSON.stringify({ timezone: f.timezone.value, expected_devices: +f.expected_devices.value, expected_mhs: +f.expected_mhs.value }) });
  $('#msg1').textContent = r.ok ? 'Saved' : await r.text(); };
$('#p').onsubmit = async e => { e.preventDefault(); const f = e.target;
  const r = await fetch('/api/password', { method: 'POST', body: JSON.stringify({ password: f.password.value, repeat: f.repeat.value }) });
  $('#msg2').textContent = r.ok ? 'Saved, sign in again' : await r.text(); };
