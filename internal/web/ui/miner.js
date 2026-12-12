const $ = s => document.querySelector(s);
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
let timer = null;
async function act(kind, tag) {
  const r = await fetch('/api/miner/' + kind, { method: 'POST', body: JSON.stringify({ tag }) });
  if (!r.ok) { $('#err').hidden = false; $('#err').textContent = await r.text(); return; }
  load();
}
async function load() {
  clearTimeout(timer);
  let v;
  try { v = await (await fetch('/api/miner/versions')).json(); } catch (e) { $('#err').hidden = false; $('#err').textContent = 'No connection'; timer = setTimeout(load, 5000); return; }
  const shipped = v.bundled ? `BFGMiner ${v.bundled_tag || ''} (shipped with the image)`.replace('  ', ' ') : '';
  $('#summary').textContent = `Active: ${v.current || shipped || 'none'}. Package type: ${v.arch}. Source: github.com/${v.repo}`;
  const busy = ['loading', 'verifying', 'installing', 'restarting'].includes(v.status.state);
  $('#busy').hidden = !busy; $('#busy').textContent = busy ? `${v.status.tag}: ${v.status.message}` : '';
  const failed = v.status.state === 'error';
  $('#err').hidden = !(failed || v.releases_error);
  $('#err').textContent = failed ? `${v.status.tag}: ${v.status.message}` : (v.releases_error ? 'Could not load the release list: ' + v.releases_error : '');
  $('#sig').hidden = v.signature_enforced;
  $('#sig').textContent = v.signature_enforced ? '' : 'Signature checking is not enabled yet. Packages are checked against their checksum file only.';
  $('#installed').innerHTML = '<tr><th>Version</th><th></th></tr>' + (v.installed.length ? v.installed.map(t =>
    `<tr><td>${esc(t)}${t === v.current ? ' (active)' : ''}</td><td>${t === v.current ? '' : `<button data-a="activate" data-t="${esc(t)}" ${busy ? 'disabled' : ''}>Switch to this</button>`}</td></tr>`).join('') : (v.bundled ? `<tr><td>${esc(shipped)}${v.current ? '' : ' (active)'}</td><td></td></tr>` : '<tr><td colspan="2">No miner version available.</td></tr>'));
  $('#available').innerHTML = '<tr><th>Version</th><th>Published</th><th>Notes</th><th></th></tr>' + (v.available.length ? v.available.map(r =>
    `<tr><td>${esc(r.tag)}${r.prerelease ? ' (pre-release)' : ''}</td><td>${esc((r.published || '').slice(0, 10))}</td><td style="text-align:left;white-space:pre-wrap;max-width:420px">${esc((r.notes || '').slice(0, 300))}</td><td>${r.installed ? 'installed' : `<button data-a="install" data-t="${esc(r.tag)}" ${busy ? 'disabled' : ''}>Install</button>`}</td></tr>`).join('') : '<tr><td colspan="4">No releases found for this architecture.</td></tr>');
  document.querySelectorAll('button[data-a]').forEach(b => b.onclick = () => act(b.dataset.a, b.dataset.t));
  timer = setTimeout(load, busy ? 2000 : 30000);
}
load();
