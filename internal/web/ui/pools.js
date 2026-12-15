const $ = s => document.querySelector(s);
const info = t => `<i class="info" tabindex="0" title="${String(t).replace(/"/g, '&quot;')}">i</i>`;
let n = 4;
const attr = v => String(v || '').replace(/"/g, '&quot;');
// One row per pool. The order of the rows is the priority: the first active pool that works is used, the others are fallbacks.
const rowHTML = p => `<div class="row">
    <div class="ctl"><label class="act"><input type="checkbox" data-f="on" ${p.url && p.enabled !== false ? 'checked' : ''}> Active ${info("Switch a pool off to keep its entry without using it. The miner only uses active pools.")}</label>
    <button type="button" data-m="up" title="Higher priority">&#9650;</button><button type="button" data-m="down" title="Lower priority">&#9660;</button></div>
    <label>URL ${info("Stratum address of the pool, e.g. stratum+tcp://host:3333. Use stratum+tls:// if the pool offers TLS. Stratum V2 pools: stratum2+tcp://host:port/KEY, where KEY is the public key of the pool (the pool publishes it). They are served by a local translator proxy; the password is not used for them.")}<input data-f="url" value="${attr(p.url)}" placeholder="stratum+tcp://host:3333 or stratum2+tcp://host:3336/KEY"></label>
    <label>Username ${info("Usually your Bitcoin address, optionally with .workername. Some pools need an account name instead.")}<input data-f="user" value="${attr(p.user)}"></label>
    <label>Password (optional) ${info("Most pools ignore it, use x. Some read options from it, check the pool documentation.")}<input data-f="pass" type="password" placeholder="${p.url ? 'unchanged' : ''}"></label></div>`;
(async () => {
  const c = await (await fetch('/api/config')).json();
  const pools = c.pools || [];
  $('#rows').innerHTML = Array.from({ length: n }, (_, i) => rowHTML(pools[i] || {})).join('');
})();
// Status line for Stratum V2: only shown while a Stratum V2 pool is active.
async function proxyLine() {
  const el = $('#proxy');
  try {
    const p = await (await fetch('/api/proxy')).json();
    if (!p.configured) { el.hidden = true; return; }
    const hosts = (p.upstreams || []).map(u => `${esc(u.host)}:${u.port}`).join(', ');
    let t;
    if (!p.available) t = '<b>Stratum V2: proxy missing.</b> This system has no Stratum V2 proxy, so these pools are not used.';
    else if (!p.running) t = `<b>Stratum V2: proxy not running.</b> Pools: ${hosts}. Look at the proxy output on the Diagnostics page.`;
    else {
      const s = p.settings || {};
      t = `<b>Stratum V2: proxy running</b> for ${Math.floor((p.uptime_secs || 0) / 60)} min. Pools in priority order: ${hosts}. ` +
        `The miner connects to ${esc(s.listen)}; the proxy aims for ${s.shares_per_minute} shares per minute and adjusts the difficulty itself.`;
    }
    el.innerHTML = t; el.hidden = false;
  } catch (e) { el.hidden = true; }
}
proxyLine(); setInterval(proxyLine, 10000);
// Move a row up or down (swaps neighbours in the page; the order is read from the page on save).
$('#rows').onclick = e => {
  const b = e.target.closest('button[data-m]'); if (!b) return;
  const row = b.closest('.row');
  if (b.dataset.m === 'up' && row.previousElementSibling) row.parentNode.insertBefore(row, row.previousElementSibling);
  if (b.dataset.m === 'down' && row.nextElementSibling) row.parentNode.insertBefore(row.nextElementSibling, row);
  $('#msg').textContent = 'Order changed, press Submit to save.';
};
$('#f').onsubmit = async e => {
  e.preventDefault();
  const body = Array.from(document.querySelectorAll('#rows .row')).map(r => {
    const g = k => r.querySelector(`[data-f="${k}"]`);
    const url = g('url').value;
    return { url, user: g('user').value, pass: g('pass').value, enabled: !!url.trim() && g('on').checked };
  });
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
    for (const r of document.querySelectorAll('#rows .row')) {
      const f = r.querySelector('[data-f="url"]');
      if (!f.value.trim()) { f.value = url; r.querySelector('[data-f="on"]').checked = true; r.querySelector('[data-f="user"]').focus(); return; }
    }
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
