const $ = s => document.querySelector(s);
(async () => {
  const i = await (await fetch('/api/tls/info')).json();
  if (!i.enabled) { $('#fp').textContent = 'HTTPS is turned off.'; return; }
  $('#fp').textContent = i.fingerprint;
  $('#exp').textContent = (i.expires || '').slice(0, 10);
  $('#names').textContent = (i.names || []).join(', ');
})();
