const $ = s => document.querySelector(s);
let n = 4;
(async () => {
  const c = await (await fetch('/api/config')).json();
  const pools = c.pools || [];
  $('#rows').innerHTML = Array.from({ length: n }, (_, i) => { const p = pools[i] || {}; return `<div class="row">
    <label>URL<input name="url${i}" value="${(p.url||'').replace(/"/g,'&quot;')}" placeholder="stratum+tcp://host:3333"></label>
    <label>Username<input name="user${i}" value="${(p.user||'').replace(/"/g,'&quot;')}"></label>
    <label>Password (optional)<input name="pass${i}" type="password" placeholder="${p.url ? 'unchanged' : ''}"></label></div>`; }).join('');
})();
$('#f').onsubmit = async e => {
  e.preventDefault(); const f = new FormData(e.target);
  const body = Array.from({ length: n }, (_, i) => ({ url: f.get('url' + i), user: f.get('user' + i), pass: f.get('pass' + i), enabled: !!f.get('url' + i).trim() }));
  const r = await fetch('/api/pools', { method: 'POST', body: JSON.stringify(body) });
  $('#msg').textContent = r.ok ? 'Saved, miner restarting' : await r.text();
};
