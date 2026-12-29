// RollMori official site lightweight client interactions (zero telemetry, zero external calls)
(function () {
  // 1. Hero live-runtime / 2-min story video switcher
  const heroBtns = document.querySelectorAll('[data-hero-mode]');
  const heroVideo = document.getElementById('hero-video-panel');
  const heroShot = document.getElementById('hero-shot-panel');
  heroBtns.forEach((btn) => {
    btn.addEventListener('click', () => {
      const mode = btn.getAttribute('data-hero-mode');
      heroBtns.forEach((b) => b.classList.toggle('active', b === btn));
      if (heroVideo && heroShot) {
        heroVideo.classList.toggle('hidden', mode !== 'video');
        heroShot.classList.toggle('hidden', mode !== 'shot');
      }
    });
  });

  // 2. Interactive real-runtime tour tabs
  const tabs = document.querySelectorAll('[data-tour-tab]');
  const titleEl = document.getElementById('tour-title');
  const descEl = document.getElementById('tour-desc');
  const imgEl = document.getElementById('tour-img');
  tabs.forEach((tab) => {
    tab.addEventListener('click', () => {
      tabs.forEach((t) => {
        const active = t === tab;
        t.classList.toggle('active', active);
        t.setAttribute('aria-selected', active ? 'true' : 'false');
      });
      if (titleEl) titleEl.textContent = tab.dataset.title || '';
      if (descEl) descEl.textContent = tab.dataset.desc || '';
      if (imgEl && tab.dataset.img) {
        imgEl.src = tab.dataset.img;
        imgEl.alt = tab.dataset.title || 'RollMori';
      }
    });
  });

  // 3. Fullscreen click-to-zoom lightbox on real Retina app screenshots
  let lb = null;
  function openLightbox(src, alt) {
    if (!lb) {
      lb = document.createElement('div');
      lb.className = 'lightbox';
      lb.innerHTML = '<button type="button" class="lightbox-close" aria-label="Close">×</button><img alt="" />';
      lb.addEventListener('click', (e) => { if (e.target === lb || e.target.classList.contains('lightbox-close')) closeLightbox(); });
      document.body.appendChild(lb);
    }
    const im = lb.querySelector('img');
    im.src = src;
    im.alt = alt || 'RollMori';
    lb.classList.remove('hidden');
  }
  function closeLightbox() {
    if (lb) lb.classList.add('hidden');
  }
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') closeLightbox(); });
  document.querySelectorAll('img.zoomable').forEach((im) => {
    im.addEventListener('click', () => openLightbox(im.currentSrc || im.src, im.alt));
  });

  // 4. Copy-to-clipboard buttons
  document.querySelectorAll('[data-copy]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const text = btn.getAttribute('data-copy') || '';
      try {
        await navigator.clipboard.writeText(text);
        const orig = btn.textContent;
        btn.textContent = btn.dataset.copied || 'Copied';
        setTimeout(() => { btn.textContent = orig; }, 1600);
      } catch {}
    });
  });

  // 5. Preserve ?ref= attribution across internal navigation & GitHub Releases links
  const ref = new URLSearchParams(window.location.search).get('ref');
  if (ref && /^[a-zA-Z0-9._-]{1,48}$/.test(ref)) {
    document.querySelectorAll('a[data-keep-ref]').forEach((a) => {
      try {
        const u = new URL(a.href, window.location.origin);
        if (!u.searchParams.has('ref')) {
          u.searchParams.set('ref', ref);
          a.href = u.toString();
        }
      } catch {}
    });
  }
})();
