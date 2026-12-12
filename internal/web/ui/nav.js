// Shared navigation for all pages (one source, so menu entries do not drift apart).
(() => {
  const pages = [['/', 'Status'], ['pools.html', 'Pools'], ['miner.html', 'Miner'], ['settings.html', 'Settings'], ['https.html', 'HTTPS'], ['diag.html', 'Diagnostics']];
  const here = location.pathname.split('/').pop() || '/';
  document.getElementById('nav').innerHTML = '<b>MineNewPeon</b>' + pages.map(([h, t]) => {
    const cur = (h === '/' ? here === '/' || here === 'index.html' : here === h);
    return `<a href="${h === '/' ? '/' : h}"${cur ? ' class="cur" aria-current="page"' : ''}>${t}</a>`;
  }).join('');
})();
