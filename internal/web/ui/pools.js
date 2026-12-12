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

const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
(async () => {
  const l = await (await fetch('/api/poollist')).json();
  $('#listinfo').innerHTML = `List last reviewed ${esc(l.geprueft_am)}` + (l.veraltet ? ' <b>(older than a year, may be outdated)</b>' : '') + '. Use at your own risk, check the pool website first.';
  const badge = t => t === 'solo'
    ? '<span class="badge solo" title="Lottery: you only get paid if your miner finds a whole block (extremely unlikely for slow miners), but then you get the full block reward.">SOLO</span>'
    : '<span class="badge shared" title="Many miners share the work and the reward: small regular payouts. A minimum payout threshold may take very long to reach with slow miners.">SHARED</span>';
  $('#suggest').innerHTML = (l.pools || []).map((p, i) => `<div class="warn">${badge(p.typ)} <b>${esc(p.name)}</b> (<a href="${esc(p.website)}" rel="noopener">site</a>)<br>
    ${esc(p.auszahlung)}, fee ${esc(p.gebuehr)}, min. difficulty ${esc(p.min_difficulty)}. ${esc(p.diff_anfrage)}<br>Username: ${esc(p.benutzername)}<br>
    ${(p.stratum_v1 || []).map((e, j) => `<button type="button" data-p="${i}" data-e="${j}" title="${esc(e.hinweis)}">Use ${esc(e.url)}</button>`).join(' ')}</div>`).join('');
  document.querySelectorAll('#suggest button').forEach(b => b.onclick = () => {
    const url = l.pools[b.dataset.p].stratum_v1[b.dataset.e].url;
    for (let i = 0; i < n; i++) { const f = $('#f').elements['url' + i]; if (!f.value.trim()) { f.value = url; $('#f').elements['user' + i].focus(); return; } }
    $('#msg').textContent = 'All four pool slots are in use, clear one first.';
  });
})();
