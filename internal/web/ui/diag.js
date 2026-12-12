const $ = s => document.querySelector(s);
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
let text = '';
async function load() {
  $('#msg').textContent = 'Loading...';
  try {
    const d = await (await fetch('/api/diag')).json();
    text = d.sections.map(s => `== ${s.title}\n${s.text}`).join('\n\n');
    $('#out').innerHTML = d.sections.map(s => `<h3>${esc(s.title)}</h3><pre class="diag">${esc(s.text)}</pre>`).join('');
    $('#msg').textContent = '';
  } catch (e) { $('#msg').textContent = 'Could not load: ' + e; }
}
$('#reload').onclick = load;
// Tests the connection from the device to every configured pool (takes up to a few seconds).
$('#pools').onclick = async () => {
  $('#msg').textContent = 'Testing...';
  try {
    const d = await (await fetch('/api/diag/pools')).json();
    const add = d.sections.map(s => `== Pool test: ${s.title}\n${s.text}`).join('\n\n');
    text += '\n\n' + add;
    $('#out').innerHTML += d.sections.map(s => `<h3>Pool test: ${esc(s.title)}</h3><pre class="diag">${esc(s.text)}</pre>`).join('');
    $('#msg').textContent = '';
  } catch (e) { $('#msg').textContent = 'Test failed: ' + e; }
};
$('#copy').onclick = async () => { try { await navigator.clipboard.writeText(text); $('#msg').textContent = 'Copied'; } catch (e) { $('#msg').textContent = 'Copy not allowed here, select the text by hand'; } };
load();
