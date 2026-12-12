// Gemeinsame Navigation für alle Seiten (eine Quelle, damit Menüpunkte nicht auseinanderlaufen).
(() => {
  const pages = [['/', 'Status'], ['pools.html', 'Pools'], ['miner.html', 'Miner'], ['settings.html', 'Settings'], ['https.html', 'HTTPS'], ['diag.html', 'Diagnostics']];
  const here = location.pathname.split('/').pop() || '/';
  document.getElementById('nav').innerHTML = '<b>MineNewPeon</b>' + pages.map(([h, t]) => {
    const cur = (h === '/' ? here === '/' || here === 'index.html' : here === h);
    return `<a href="${h === '/' ? '/' : h}"${cur ? ' class="cur" aria-current="page"' : ''}>${t}</a>`;
  }).join('');
})();
