const $ = s => document.querySelector(s);
(async () => {
  const t = await (await fetch('/api/tls')).json();
  if (!t.enabled) return;
  $('#regen').hidden = false;
  $('#notice').hidden = !(t.dropped > 0);
})();
$('#regen').onclick = async () => {
  if (!confirm('Create a new CA? You must import the new CA certificate again on every computer.')) return;
  const r = await fetch('/api/tls/regenerate-ca', { method: 'POST' });
  $('#msg').textContent = r.ok ? 'Done. Download and import the new CA certificate now.' : await r.text();
  if (r.ok) $('#notice').hidden = true;
};
