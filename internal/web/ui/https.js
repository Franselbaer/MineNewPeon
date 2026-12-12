const $ = s => document.querySelector(s);
(async () => {
  const t = await (await fetch('/api/tls')).json();
  if (!t.enabled) return;
  $('#regen').hidden = false;
  const i = await (await fetch('/api/tls/info')).json();
  $('#fp').textContent = i.fingerprint || 'n/a';
  $('#caexp').textContent = (i.ca_expires || '').slice(0, 10);
  $('#srvexp').textContent = (i.server_expires || '').slice(0, 10);
  $('#notice').hidden = !(t.dropped > 0);
})();
$('#regen').onclick = async () => {
  if (!confirm('Create a new CA? You must import the new CA certificate again on every computer.')) return;
  const r = await fetch('/api/tls/regenerate-ca', { method: 'POST' });
  $('#msg').textContent = r.ok ? 'Done. Download and import the new CA certificate now.' : await r.text();
  if (r.ok) $('#notice').hidden = true;
};
