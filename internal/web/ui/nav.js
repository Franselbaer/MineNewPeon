// Shared navigation for all pages (one source, so menu entries do not drift apart).
(() => {
  const pages = [['/', 'Status'], ['pools.html', 'Pools'], ['miner.html', 'Miner'], ['settings.html', 'Settings'], ['api.html', 'Api'], ['https.html', 'HTTPS'], ['diag.html', 'Diagnostics']];
  const here = location.pathname.split('/').pop() || '/';
  // simple pickaxe-free mark: a block with a spark, in the accent colour
  const logo = '<svg viewBox="0 0 32 32" aria-hidden="true"><rect x="3" y="3" width="26" height="26" rx="7" fill="var(--accent)"/><path d="M9 21l5-10 3 6 2-4 4 8z" fill="var(--accent-ink)"/></svg>';
  document.getElementById('nav').innerHTML = `<b>${logo}MineNewPeon</b><span class="links">` + pages.map(([h, t]) => {
    const cur = (h === '/' ? here === '/' || here === 'index.html' : here === h);
    return `<a href="${h === '/' ? '/' : h}"${cur ? ' class="cur" aria-current="page"' : ''}>${t}</a>`;
  }).join('') + '</span><button id="bgtoggle" type="button" class="secondary" aria-pressed="true" title="Background animation">&#10042;</button>';
  // The animated background is optional and has its own script.
  const s = document.createElement('script');
  s.src = 'bg.js'; s.onload = () => window.mnpBgApply && window.mnpBgApply();
  document.head.appendChild(s);
})();
