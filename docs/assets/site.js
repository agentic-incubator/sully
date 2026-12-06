/* sully explainer: the post office story, parallax and a few small comforts. No dependencies.
   Adapted from willy's explainer (MIT, same owner): https://github.com/agentic-incubator/willy
   The page reads in full without this file; it only moves the pictures. */
(() => {
  'use strict';

  const root = document.documentElement;
  root.classList.add('js');
  const $ = (sel, el = document) => el.querySelector(sel);
  const $$ = (sel, el = document) => [...el.querySelectorAll(sel)];
  const clamp = (v, lo = 0, hi = 1) => Math.min(hi, Math.max(lo, v));

  const stage = $('#stage');
  const story = $('.story');
  const steps = $$('.step');
  const titleCard = $('.title-card');
  const stops = $('#stops');
  const small = matchMedia('(max-width: 900px)');
  const lastStep = steps.length ? Number(steps[steps.length - 1].dataset.step) : 0;

  /* ── motion on or off ─────────────────────────────────────────── */
  const prefersLess = matchMedia('(prefers-reduced-motion: reduce)');
  let motion = !prefersLess.matches;
  try {
    const saved = localStorage.getItem('sully-motion');
    if (saved === 'on' || saved === 'off') motion = saved === 'on';
  } catch { /* private mode: fall back to the system setting */ }

  const toggle = $('#motionToggle');
  function applyMotion() {
    root.classList.toggle('no-motion', !motion);
    if (toggle) {
      toggle.setAttribute('aria-pressed', String(motion));
      $('.mt-label', toggle).textContent = motion ? 'Motion on' : 'Motion off';
    }
    if (!motion) {
      $$('.par, .drift').forEach((el) => { el.style.translate = ''; });
    }
    requestUpdate();
  }
  if (toggle) {
    toggle.addEventListener('click', () => {
      motion = !motion;
      try { localStorage.setItem('sully-motion', motion ? 'on' : 'off'); } catch { /* ignore */ }
      applyMotion();
    });
  }

  /* ── the pile of letters on the counter ───────────────────────── */
  // A small seeded generator, so the pile is the same pile on every visit.
  function seeded(seed) {
    return () => {
      seed = (seed + 0x6d2b79f5) | 0;
      let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }
  const PAPERS = ['#FFF6E0', '#FFFFFF', '#FFE9A8', '#D8C8FF', '#C4F5F8', '#FFD0DC', '#C9F3EC'];

  function buildPile() {
    const pile = $('.pile');
    if (!pile || !stage) return;
    const rand = seeded(20261205);
    const between = (lo, hi) => lo + rand() * (hi - lo);
    const few = small.matches;
    const css = getComputedStyle(stage);
    const counter = parseFloat(css.getPropertyValue('--counter-h')) || 23;
    // Keep the pile low in front of Moxie's face and Sully's eye, so both can still be seen. Each is
    // measured where it stands (offsetLeft), even while Sully is still off stage waiting to walk in.
    // [centre and half width in % of the pile, highest letter there in cqh]
    const faces = pile.offsetWidth > 0
      ? [['.moxie', 0.42, counter + 3], ['.sully', 0.3, counter + 1]].map(([sel, half, cap]) => {
          const el = $(sel, stage);
          return [((el.offsetLeft - pile.offsetLeft) / pile.offsetWidth) * 100, ((el.offsetWidth * half) / pile.offsetWidth) * 100, cap];
        })
      : [[33, 13, counter + 3]];
    // [wave, how many, lowest, highest], heights in cqh above the floor
    const waves = [
      [2, few ? 8 : 13, counter - 2, counter + 5],
      [3, few ? 14 : 24, 2, counter + 16],
      [4, few ? 12 : 20, counter + 4, counter + 27],
    ];
    const frag = document.createDocumentFragment();
    for (const [wave, count, lo, hi] of waves) {
      for (let i = 0; i < count; i++) {
        const x = ((i + 0.5) / count) * 100 + between(-3, 3);
        const near = faces.find(([at, half]) => Math.abs(x - at) < half);
        const top = near ? Math.min(hi, near[2]) : hi;
        const el = document.createElement('span');
        el.className = `pe w${wave}`;
        el.style.cssText =
          `left:${x.toFixed(1)}%;bottom:${between(Math.min(lo, top), top).toFixed(1)}cqh;` +
          `--r:${between(-30, 30).toFixed(0)}deg;--s:${between(0.85, 1.2).toFixed(2)};` +
          `--env:${PAPERS[Math.floor(rand() * PAPERS.length)]};--delay:${Math.round(rand() * 480)}ms;` +
          // when it starts to fall, which way it sways, and how it bobs once it has landed
          `--fall:${Math.round(between(0, 2200))}ms;--sw:${rand() < 0.5 ? -1 : 1};` +
          `--ft:${between(2.4, 3.8).toFixed(2)}s;--fd:${(-between(0, 3)).toFixed(2)}s`;
        el.innerHTML = '<svg viewBox="0 0 80 56"><use href="#env"/></svg>';
        frag.append(el);
      }
    }
    pile.replaceChildren(frag);
  }

  /* ── mail that keeps arriving ────────────────────────────────── */
  // Letters fall from the top in every scene. Group 1 falls in every scene, group 2 when it is busy,
  // group 3 only in the flood; site.css says which is which, and where they land.
  function buildRain() {
    const rain = $('.rain');
    if (!rain) return;
    const rand = seeded(20261206);
    const between = (lo, hi) => lo + rand() * (hi - lo);
    const groups = small.matches ? [2, 4, 4] : [2, 5, 9];
    const frag = document.createDocumentFragment();
    groups.forEach((count, g) => {
      for (let i = 0; i < count; i++) {
        // Group 1 falls at the two ends of the counter, clear of every face.
        const at = g === 0 ? [0.06, 0.95][i] : between(0.04, 0.97);
        const el = document.createElement('span');
        el.className = `rd g${g + 1}`;
        el.style.cssText =
          `--at:${at.toFixed(3)};--j:${between(-0.5, 0.5).toFixed(2)};--sw:${rand() < 0.5 ? -1 : 1};` +
          `--rt:${between(2.6, 3.6).toFixed(2)}s;--rdl:${(-between(0, 3.6)).toFixed(2)}s;--rr:${between(-25, 25).toFixed(0)}deg;` +
          `--env:${PAPERS[Math.floor(rand() * PAPERS.length)]}`;
        el.innerHTML = '<svg viewBox="0 0 80 56"><use href="#env"/></svg>';
        frag.append(el);
      }
    });
    rain.replaceChildren(frag);
  }

  /* ── which card of the story are we on? ───────────────────────── */
  let step = -1;
  let walkTimer = 0;
  const WALK_MS = 3400; // as long as .sully's transition in site.css

  function setStep(n) {
    if (n === step || !stage) return;
    const before = step;
    step = n;
    stage.dataset.step = String(n);
    for (let k = 1; k <= lastStep; k++) stage.classList.toggle(`ge${k}`, n >= k);
    // Sully saunters in when the story reaches her, and back out when it is scrolled back; never when the
    // page opens part-way down.
    const sully = $('.sully', stage);
    if (sully && motion && before >= 0 && (before < 6) !== (n < 6)) {
      sully.classList.add('is-walking');
      clearTimeout(walkTimer);
      walkTimer = setTimeout(() => sully.classList.remove('is-walking'), WALK_MS);
    }
  }

  /* ── everything that follows the scroll position ──────────────── */
  const pars = $$('.par').map((el) => ({ el, speed: Number(el.dataset.speed) }));
  const drifts = $$('.drift').map((el) => ({ el, speed: Number(el.dataset.speed) }));
  const stopEls = $$('.stop');
  let queued = false;

  function requestUpdate() {
    if (queued) return;
    queued = true;
    requestAnimationFrame(update);
  }

  function update() {
    queued = false;
    const vh = window.innerHeight;
    const y = window.scrollY;
    const max = root.scrollHeight - vh;
    root.style.setProperty('--page-p', max > 0 ? clamp(y / max).toFixed(4) : '0');

    // The story: which card has reached the reading line. On a phone the post office sits on the
    // top half of the screen, so the line is lower.
    if (story && stage) {
      const line = vh * (small.matches ? 0.82 : 0.52);
      let n = 0;
      for (const s of steps) {
        if (s.getBoundingClientRect().top <= line) n = Number(s.dataset.step);
        else break;
      }
      setStep(n);
    }

    // The route: the lamp travels down the line and lights each stop as it passes.
    if (stops) {
      const rb = stops.getBoundingClientRect();
      const lamp = vh * 0.62;
      stops.style.setProperty('--route-p', clamp((lamp - rb.top) / rb.height).toFixed(4));
      for (const s of stopEls) {
        const r = s.getBoundingClientRect();
        s.classList.toggle('lit', r.top + r.height * 0.35 < lamp);
      }
    }

    if (!motion) return;
    if (y < vh * 1.2) {
      for (const { el, speed } of pars) el.style.translate = `0 ${(y * speed).toFixed(1)}px`;
    }
    for (const { el, speed } of drifts) {
      const r = el.parentElement.getBoundingClientRect();
      if (r.bottom < -200 || r.top > vh + 200) continue;
      el.style.translate = `0 ${((r.top + r.height / 2 - vh / 2) * speed).toFixed(1)}px`;
    }
  }

  window.addEventListener('scroll', requestUpdate, { passive: true });
  window.addEventListener('resize', requestUpdate);

  /* ── the title card changes its colours on the beat ───────────── */
  let world = 0;
  let titleVisible = true;
  if (titleCard) {
    setInterval(() => {
      if (!motion || !titleVisible || document.hidden) return;
      world = (world + 1) % 4;
      titleCard.dataset.world = String(world);
    }, 2600);
  }

  // Scenes that are off screen stop animating.
  const resting = new IntersectionObserver((entries) => {
    for (const entry of entries) {
      entry.target.classList.toggle('is-off', !entry.isIntersecting);
      if (entry.target === titleCard) titleVisible = entry.isIntersecting;
    }
  }, { rootMargin: '120px 0px' });
  [titleCard, stage, $('.route'), $('.foot-scene')].filter(Boolean).forEach((el) => resting.observe(el));

  /* ── copy buttons ─────────────────────────────────────────────── */
  $$('.code').forEach((block) => {
    const button = $('.copy', block);
    if (!button) return;
    button.hidden = false;
    button.addEventListener('click', async () => {
      const text = block.dataset.copy;
      try {
        await navigator.clipboard.writeText(text);
      } catch {
        const range = document.createRange();
        range.selectNodeContents($('code', block));
        const sel = getSelection();
        sel.removeAllRanges();
        sel.addRange(range);
        button.textContent = 'Selected';
        return;
      }
      button.textContent = 'Copied';
      button.classList.add('done');
      setTimeout(() => { button.textContent = 'Copy'; button.classList.remove('done'); }, 1600);
    });
  });

  /* ── go ───────────────────────────────────────────────────────── */
  buildPile();
  buildRain();
  small.addEventListener('change', () => { buildPile(); buildRain(); requestUpdate(); });
  applyMotion();
  update();
})();
