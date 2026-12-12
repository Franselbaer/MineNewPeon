const $ = s => document.querySelector(s);
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const tiers = ['hour', 'day', 'week', 'month', 'year'];
$('#graphs').innerHTML = tiers.map(t => `<img id="g-${t}" src="/graph/${t}.svg" alt="${t}" width="460">`).join('');
const dur = s => { s = Math.floor(s); const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60); return (d ? d + 'd ' : '') + (h ? h + 'h ' : '') + m + 'm ' + (s % 60) + 's'; };
// Friendly notes instead of raw connection errors.
function minerNote(s) {
  if (s.miner_state === 'no_pool') return '<div class="warn">No pool set up yet, so the miner is stopped. Add a pool on the <a href="pools.html">Pools</a> page to start mining.</div>';
  if (s.miner_error) return `<div class="warn">The miner is starting or restarting. It restarts at most every 10 seconds, for example while the pool cannot be reached. Check the pool address on the <a href="pools.html">Pools</a> page. Details: ${esc(s.miner_error)}</div>`;
  return '';
}
async function refresh() {
  if (document.hidden) return; // hidden tab: no load on small devices
  try {
    const r = await fetch('/api/status'); const s = await r.json();
    $('#alerts').innerHTML = (s.alerts || []).map(a => `<div class="alert">${esc(a)}</div>`).join('') + minerNote(s);
    $('#info').innerHTML = `<tr><td>Temp</td><td id="temp">${s.system.temp_c.toFixed(1)} °C</td><td>Miner version</td><td id="minerver">${esc(s.miner_version)}</td></tr>
      <tr><td>CPU load</td><td>${s.system.load1} / ${s.system.load5} / ${s.system.load15}</td><td>Version</td><td>${esc(s.version)}</td></tr>
      <tr><td>Uptime</td><td>${dur(s.system.uptime_secs)}</td><td>Miner uptime</td><td>${dur(s.miner_uptime_secs)}</td></tr>
      <tr><td>Best share</td><td>${s.summary.BestShare}</td><td>Hashrate</td><td id="mhs">${s.summary.MHS.toFixed(2)} MH/s</td></tr>`;
    $('#pools').innerHTML = '<tr><th>URL</th><th>User</th><th>Status</th><th>Pr</th><th>GW</th><th>Acc</th><th>Rej</th><th>Disc</th><th>Best</th></tr>' +
      (s.pools || []).map(p => `<tr><td>${esc(p.URL)}</td><td>${esc((p.User||'').slice(0, 14))}</td><td class="pstatus">${esc(p.Status)}</td><td>${p.Priority}</td><td>${p.GetWorks}</td><td>${p.Accepted}</td><td>${p.Rejected}</td><td>${p.Discarded}</td><td>${p.BestShare}</td></tr>`).join('');
    $('#devices').innerHTML = '<tr><th>Name</th><th>ID</th><th>Temp</th><th>Hash rate</th><th>Accept</th><th>Reject</th><th>Error</th><th>Utility</th></tr>' +
      (s.devices || []).map(d => `<tr><td>${esc(d.Name)}</td><td>${d.ID}</td><td>${d.Temp}</td><td>${d.MHS.toFixed(2)} MH/s</td><td>${d.Accepted}</td><td>${d.Rejected}</td><td>${d.Errors}</td><td>${d.Utility}</td></tr>`).join('');
  } catch (e) { $('#alerts').innerHTML = '<div class="alert">No connection</div>'; }
}
// Graphs change slowly: reload them once a minute, not with every status poll.
function refreshGraphs() { if (document.hidden) return; for (const t of tiers) $('#g-' + t).src = `/graph/${t}.svg?` + Date.now(); }
document.querySelectorAll('button[data-a]').forEach(b => b.onclick = async () => {
  if (b.dataset.a !== 'restart-miner' && !confirm(b.textContent + '?')) return;
  const r = await fetch('/api/action/' + b.dataset.a, { method: 'POST' });
  $('#msg').textContent = r.ok ? 'OK' : await r.text();
});
refresh(); setInterval(refresh, 15000); setInterval(refreshGraphs, 60000);
document.addEventListener('visibilitychange', () => { if (!document.hidden) { refresh(); refreshGraphs(); } });
