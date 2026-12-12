const $ = s => document.querySelector(s);
const info = t => `<i class="info" tabindex="0" title="${String(t).replace(/"/g, '&quot;')}">i</i>`;
let n = 4;
(async () => {
  const c = await (await fetch('/api/config')).json();
  const pools = c.pools || [];
  $('#rows').innerHTML = Array.from({ length: n }, (_, i) => { const p = pools[i] || {}; return `<div class="row">
    <label>URL ${info("Stratum address of the pool, e.g. stratum+tcp://host:3333. Use stratum+tls:// if the pool offers TLS.")}<input name="url${i}" value="${(p.url||'').replace(/"/g,'&quot;')}" placeholder="stratum+tcp://host:3333"></label>
    <label>Username ${info("Usually your Bitcoin address, optionally with .workername. Some pools need an account name instead.")}<input name="user${i}" value="${(p.user||'').replace(/"/g,'&quot;')}"></label>
    <label>Password (optional) ${info("Most pools ignore it, use x. Some read options from it, check the pool documentation.")}<input name="pass${i}" type="password" placeholder="${p.url ? 'unchanged' : ''}"></label></div>`; }).join('');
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
    ${esc(p.auszahlung)}, fee ${esc(p.gebuehr)}, min. difficulty ${esc(p.min_difficulty)} ${info('Share difficulty: the higher it is, the longer a slow miner waits for one accepted share. Expected time per share = difficulty x 4.29 billion / hashrate in H/s.')}${shareTime(p)}. ${esc(p.diff_anfrage)}<br>Username: ${esc(p.benutzername)}<br>
    ${(p.stratum_v1 || []).map((e, j) => `<button type="button" data-p="${i}" data-e="${j}" title="${esc(e.hinweis)}">Use ${esc(e.url)}</button>`).join(' ')}</div>`).join('');
  document.querySelectorAll('#suggest button').forEach(b => b.onclick = () => {
    const url = l.pools[b.dataset.p].stratum_v1[b.dataset.e].url;
    for (let i = 0; i < n; i++) { const f = $('#f').elements['url' + i]; if (!f.value.trim()) { f.value = url; $('#f').elements['user' + i].focus(); return; } }
    $('#msg').textContent = 'All four pool slots are in use, clear one first.';
  });
})();

let expectedMHs = 0;
fetch('/api/config').then(r => r.json()).then(c => { expectedMHs = c.expected_mhs || 0; });
function shareTime(p) {
  if (!p.min_diff_wert || !expectedMHs) return '';
  const s = p.min_diff_wert * 4294967296 / (expectedMHs * 1e6);
  const t = s < 120 ? Math.round(s) + ' s' : s < 7200 ? Math.round(s / 60) + ' min' : (s / 3600).toFixed(1) + ' h';
  return ` (about one share every ${t} at your expected hashrate)`;
}
