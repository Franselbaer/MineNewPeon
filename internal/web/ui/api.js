const $ = s => document.querySelector(s);
const post = (url, body) => fetch(url, {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body || {})});
const say = (el, t) => { el.textContent = t; };
const when = s => s ? new Date(s).toLocaleString() : 'never';

async function load() {
  const c = await (await fetch('/api/apiconf')).json();
  const f = $('#f');
  f.enabled.checked = c.enabled;
  f.metrics_enabled.checked = c.metrics_enabled;
  f.cache_secs.value = c.cache_secs;
  f.rate_limit.value = c.rate_limit;
  f.rate_limit_anon.value = c.rate_limit_anon;
  $('#notls').hidden = c.https;
  const box = $('#tokens');
  box.replaceChildren();
  $('#notokens').hidden = c.tokens.length > 0;
  for (const t of c.tokens) {
    const row = document.createElement('p');
    const b = document.createElement('b');
    b.textContent = t.name;
    row.append(b, ' (' + t.scope + ', ends in ' + t.hint + ', created ' + when(t.created) + ', last used ' + when(t.last_used) + ') ');
    const rev = document.createElement('button');
    rev.type = 'button'; rev.className = 'secondary'; rev.textContent = 'Revoke';
    rev.onclick = async () => {
      if (!confirm('Revoke the token "' + t.name + '"? Tools that use it stop working.')) return;
      const r = await post('/api/apitoken/' + encodeURIComponent(t.id) + '/revoke');
      if (!r.ok) say($('#msg2'), await r.text());
      load();
    };
    row.append(rev);
    box.append(row);
  }
}

$('#f').onsubmit = async e => {
  e.preventDefault();
  const f = e.target;
  const r = await post('/api/apiconf', {enabled: f.enabled.checked, metrics_enabled: f.metrics_enabled.checked, cache_secs: +f.cache_secs.value, rate_limit: +f.rate_limit.value, rate_limit_anon: +f.rate_limit_anon.value});
  say($('#msg1'), r.ok ? 'Saved.' : await r.text());
  if (r.ok) load();
};

$('#t').onsubmit = async e => {
  e.preventDefault();
  const f = e.target;
  const r = await post('/api/apitoken', {name: f.name.value, scope: f.scope.value});
  if (!r.ok) { say($('#msg2'), await r.text()); return; }
  const t = await r.json();
  say($('#msg2'), '');
  say($('#tokentext'), t.token);
  $('#newtoken').hidden = false;
  f.name.value = '';
  load();
};

$('#copy').onclick = async () => {
  try { await navigator.clipboard.writeText($('#tokentext').textContent); say($('#msg2'), 'Copied.'); }
  catch { const r = document.createRange(); r.selectNodeContents($('#tokentext')); const s = getSelection(); s.removeAllRanges(); s.addRange(r); say($('#msg2'), 'Select and copy the token by hand.'); }
};
$('#done').onclick = () => { say($('#tokentext'), ''); $('#newtoken').hidden = true; say($('#msg2'), ''); };

load();
