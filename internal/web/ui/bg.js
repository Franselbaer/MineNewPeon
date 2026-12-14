// Optional animated background: slowly drifting points joined by thin lines. Drawn on one canvas behind the page.
// It can be switched off with the button in the top bar (remembered in this browser), is off for visitors who asked
// their system for reduced motion, stops while the tab is hidden and draws at most 15 frames per second.
(() => {
  const KEY = 'mnp-bg';
  const MIN_MS = 66; // 15 frames per second at most
  const saved = localStorage.getItem(KEY);
  const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
  let on = saved === null ? !reduced : saved === '1';
  const cv = document.createElement('canvas');
  cv.id = 'bg'; cv.setAttribute('aria-hidden', 'true');
  document.body.prepend(cv);
  const ctx = cv.getContext('2d');
  let w = 0, h = 0, pts = [], raf = 0, last = 0, rgb = '78,161,234';
  const colour = () => {
    const c = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim();
    const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(c);
    if (m) rgb = [1, 2, 3].map(i => parseInt(m[i], 16)).join(',');
  };
  const size = () => {
    const d = Math.min(devicePixelRatio || 1, 2);
    w = innerWidth; h = innerHeight;
    cv.width = w * d; cv.height = h * d; ctx.setTransform(d, 0, 0, d, 0, 0);
    const n = Math.max(18, Math.min(70, Math.round(w * h / 22000)));
    while (pts.length < n) pts.push({ x: Math.random() * w, y: Math.random() * h, vx: (Math.random() - .5) * .35, vy: (Math.random() - .5) * .35 });
    pts.length = n;
  };
  const frame = t => {
    raf = requestAnimationFrame(frame);
    if (t - last < MIN_MS) return;
    const step = Math.min(4, (t - last) / 33); // speed stays the same whatever the frame rate
    last = t;
    ctx.clearRect(0, 0, w, h);
    const link = Math.min(170, Math.max(110, w / 9));
    for (const p of pts) {
      p.x += p.vx * step; p.y += p.vy * step;
      if (p.x < -20) p.x = w + 20; else if (p.x > w + 20) p.x = -20;
      if (p.y < -20) p.y = h + 20; else if (p.y > h + 20) p.y = -20;
    }
    ctx.lineWidth = 1;
    for (let i = 0; i < pts.length; i++) {
      for (let j = i + 1; j < pts.length; j++) {
        const dx = pts[i].x - pts[j].x, dy = pts[i].y - pts[j].y, d = Math.hypot(dx, dy);
        if (d < link) {
          ctx.strokeStyle = `rgba(${rgb},${(1 - d / link) * .35})`;
          ctx.beginPath(); ctx.moveTo(pts[i].x, pts[i].y); ctx.lineTo(pts[j].x, pts[j].y); ctx.stroke();
        }
      }
    }
    ctx.fillStyle = `rgba(${rgb},.7)`;
    for (const p of pts) { ctx.beginPath(); ctx.arc(p.x, p.y, 1.8, 0, 6.2832); ctx.fill(); }
  };
  const start = () => { if (!raf && on && !document.hidden) { colour(); raf = requestAnimationFrame(frame); } };
  const stop = () => { cancelAnimationFrame(raf); raf = 0; ctx.clearRect(0, 0, w, h); };
  const apply = () => {
    cv.hidden = !on;
    const b = document.getElementById('bgtoggle');
    if (b) { b.setAttribute('aria-pressed', on ? 'true' : 'false'); b.title = on ? 'Background animation: on' : 'Background animation: off'; }
    on ? start() : stop();
  };
  addEventListener('resize', size);
  document.addEventListener('visibilitychange', () => { document.hidden ? stop() : apply(); });
  matchMedia('(prefers-color-scheme: light)').addEventListener('change', colour);
  size();
  document.addEventListener('click', e => {
    if (e.target.closest && e.target.closest('#bgtoggle')) { on = !on; localStorage.setItem(KEY, on ? '1' : '0'); apply(); }
  });
  window.mnpBgApply = apply; // the top bar calls this once its button exists
  apply();
})();
