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
    if (stage) syncSorting();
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

  /* ── Sully's arms: she carries the mail to its month ─────────── */
  // At cards 8, 9 and 14 three of her tentacles take turns. Each reaches into the gap beside her, picks
  // up a bundle, stretches up to a pigeonhole and puts it in. They are drawn on the stage, not in her
  // picture, so they can reach that far; each starts behind her head.
  const SORTING = [8, 9, 14];
  const reach = $('.reach');
  const SVG_NS = 'http://www.w3.org/2000/svg';
  const SHOULDERS = [[64, 150], [58, 170], [62, 190]]; // in her picture (240 by 330)
  const COLS = [78.5, 199.5, 320.5, 441.5]; // the pigeonholes' middles in theirs (520 by 340)
  const ROWS = [62, 163, 264];
  const BIN_ORDER = [10, 3, 7, 0, 11, 5, 8, 1, 6, 2, 9, 4];
  const ERRAND_MS = 2100; // one trip: reach, pick up, carry, put in, back
  const TAKE = 6; // letters taken from the pile in one bundle
  const BUNDLE =
    '<use href="#env" x="-26" y="-22" width="44" height="31" transform="rotate(-10)" style="--env:#C4F5F8"/>' +
    '<use href="#env" x="-20" y="-14" width="44" height="31" transform="rotate(6)" style="--env:#FFF6E0"/>';
  const ease = (t) => (t < 0.5 ? 2 * t * t : 1 - ((-2 * t + 2) ** 2) / 2);
  const lerp = (a, b, t) => a + (b - a) * t;
  let geo = null;
  let arms = [];
  let sortFrame = 0;
  let sortStart = 0;
  let binTurn = 0;
  let arrived = true; // false while Sully is still walking to her place

  // Where things are, in stage pixels. Measured from layout (offsetLeft and friends), so a walk or a
  // wobble in progress does not move the targets.
  function layoutMail() {
    if (!stage || !reach) return;
    const sully = $('.sully', stage);
    const moxie = $('.moxie', stage);
    const holes = $('.holes', stage);
    const counter = $('.counter', stage);
    const k = sully.offsetWidth / 240;
    const left = sully.offsetLeft - sully.offsetWidth / 2;
    const hk = holes.offsetWidth / 520;
    const H = stage.clientHeight;
    // the gap between Moxie's side and Sully's, where new mail lands and her arms pick it up
    const gapL = moxie.offsetLeft + moxie.offsetWidth * 0.42;
    const gapR = left + 34 * k;
    geo = {
      k,
      H,
      pickX: (gapL + gapR) / 2,
      pickW: Math.max(gapR - gapL, 24 * k),
      pickY: counter.offsetTop - 0.016 * H,
      shoulders: SHOULDERS.map(([x, y]) => [left + x * k, sully.offsetTop + y * k]),
      bins: ROWS.flatMap((y) => COLS.map((x) => [holes.offsetLeft + x * hk, holes.offsetTop + y * hk])),
    };
    reach.setAttribute('viewBox', `0 0 ${stage.clientWidth} ${H}`);
    stage.style.setProperty('--pick-x', `${geo.pickX.toFixed(1)}px`);
    stage.style.setProperty('--pick-w', `${geo.pickW.toFixed(1)}px`);
  }

  function buildArms() {
    if (!reach) return;
    const make = (tag, cls) => {
      const el = document.createElementNS(SVG_NS, tag);
      el.setAttribute('class', cls);
      return el;
    };
    arms = SHOULDERS.map(() => {
      const ink = make('path', 'arm-ink');
      const skin = make('path', 'arm-skin');
      const dots = [0, 1, 2].map(() => make('circle', 'arm-dot'));
      const bundle = make('g', 'arm-bundle');
      bundle.innerHTML = BUNDLE;
      const g = make('g', 'arm');
      g.append(ink, skin, ...dots, bundle);
      return { g, ink, skin, dots, bundle, errand: -1, pick: null, bin: null, took: false };
    });
    reach.replaceChildren(...arms.map((arm) => arm.g));
  }

  function newErrand(arm, i, errand) {
    arm.errand = errand;
    arm.took = false;
    arm.bin = geo.bins[BIN_ORDER[binTurn++ % BIN_ORDER.length]];
    const along = ((errand * 0.618 + i * 0.37) % 1) - 0.5; // a different spot in the gap each time
    arm.pick = [geo.pickX + along * geo.pickW * 0.6, geo.pickY];
  }

  // Where the tip of an arm is, u of the way through a trip, and how much of a bundle it holds.
  function tripAt(arm, u, rest) {
    const { pick, bin } = arm;
    const H = geo.H;
    if (u < 0.26) { // reach down into the gap
      const v = ease(u / 0.26);
      return [lerp(rest[0], pick[0], v), lerp(rest[1], pick[1], v) - Math.sin(Math.PI * v) * 0.04 * H, 0];
    }
    if (u < 0.36) { // pick a bundle up
      const v = (u - 0.26) / 0.1;
      return [pick[0], pick[1] + Math.sin(Math.PI * v) * 0.012 * H, clamp((v - 0.3) / 0.5)];
    }
    if (u < 0.72) { // carry it up to its pigeonhole
      const v = ease((u - 0.36) / 0.36);
      return [lerp(pick[0], bin[0], v), lerp(pick[1], bin[1], v) - Math.sin(Math.PI * v) * 0.08 * H, 1];
    }
    if (u < 0.8) { // put it in
      const v = (u - 0.72) / 0.08;
      return [bin[0], bin[1] + Math.sin(Math.PI * v) * 0.015 * H, 1 - clamp((v - 0.2) / 0.6)];
    }
    const v = ease((u - 0.8) / 0.2); // and back
    return [lerp(bin[0], rest[0], v), lerp(bin[1], rest[1], v) - Math.sin(Math.PI * v) * 0.03 * H, 0];
  }

  // At card 8 the bundle is real: the letters nearest the arm leave the pile and fly into its tip.
  function takeFromPile(tip) {
    if (step !== 8) return;
    const pile = $('.pile', stage);
    const near = $$('.pe:not(.taken)', pile)
      .map((el) => {
        const x = pile.offsetLeft + el.offsetLeft;
        const y = pile.offsetTop + el.offsetTop + el.offsetHeight / 2;
        return { el, x, y, d: Math.hypot(tip[0] - x, tip[1] - y) };
      })
      .sort((a, b) => a.d - b.d)
      .slice(0, TAKE);
    for (const { el, x, y } of near) {
      el.style.setProperty('--tx', `${(tip[0] - x).toFixed(0)}px`);
      el.style.setProperty('--ty', `${(tip[1] - y).toFixed(0)}px`);
      el.classList.add('taken');
    }
  }

  function drawArm(arm, i, from, tip, t) {
    const { k } = geo;
    const [sx, sy] = from;
    const [tx, ty, hold] = tip;
    const d = Math.hypot(tx - sx, ty - sy) || 1;
    const up = clamp((sy - ty) / d, -1, 1);
    const wobble = Math.sin(t / 280 + i * 2.1) * 0.05 * d;
    // Out and up first when reaching high, so the arm passes over Moxie's head rather than behind it;
    // the tip is reached from below when reaching up, from above when reaching down.
    const c1 = [sx - 0.3 * d, sy - 0.3 * d * Math.max(up, -0.3) + wobble];
    const c2 = [tx + 0.25 * d, ty + 0.3 * d * up - wobble * 0.5];
    const path = `M${sx.toFixed(1)} ${sy.toFixed(1)}C${c1[0].toFixed(1)} ${c1[1].toFixed(1)} ${c2[0].toFixed(1)} ${c2[1].toFixed(1)} ${tx.toFixed(1)} ${ty.toFixed(1)}`;
    arm.ink.setAttribute('d', path);
    arm.ink.setAttribute('stroke-width', (20 * k).toFixed(1));
    arm.skin.setAttribute('d', path);
    arm.skin.setAttribute('stroke-width', (11 * k).toFixed(1));
    const length = arm.skin.getTotalLength();
    arm.dots.forEach((dot, n) => {
      const p = arm.skin.getPointAtLength(length * (0.5 + n * 0.16));
      dot.setAttribute('cx', p.x.toFixed(1));
      dot.setAttribute('cy', p.y.toFixed(1));
      dot.setAttribute('r', (2.6 * k).toFixed(1));
      dot.setAttribute('stroke-width', (1.8 * k).toFixed(1));
    });
    // the bundle sits just above and to the left of the tip, which holds its corner
    const s = hold * 0.9 * k;
    const tilt = Math.sin(t / 200 + i) * 6;
    arm.bundle.setAttribute('transform', `translate(${(tx - 8 * k).toFixed(1)} ${(ty - 10 * k).toFixed(1)}) rotate(${tilt.toFixed(1)}) scale(${s.toFixed(3)})`);
  }

  function sortingNow() {
    return Boolean(stage && reach && motion && arrived && SORTING.includes(step) && !stage.classList.contains('is-off') && !document.hidden);
  }

  function sortLoop(now) {
    sortFrame = 0;
    if (!sortingNow()) {
      stage.classList.remove('is-sorting');
      sortStart = 0;
      arms.forEach((arm) => { arm.errand = -1; });
      return;
    }
    if (!geo) layoutMail();
    if (!sortStart) sortStart = now;
    const t = now - sortStart;
    arms.forEach((arm, i) => {
      const from = geo.shoulders[i];
      const rest = [from[0] - 36 * geo.k, from[1] + 56 * geo.k];
      const local = t - (i * ERRAND_MS) / arms.length; // the arms take turns
      let tip = [rest[0], rest[1], 0];
      if (local >= 0) {
        const errand = Math.floor(local / ERRAND_MS);
        const u = (local % ERRAND_MS) / ERRAND_MS;
        if (errand !== arm.errand) newErrand(arm, i, errand);
        tip = tripAt(arm, u, rest);
        if (u >= 0.3 && !arm.took) {
          arm.took = true;
          takeFromPile(tip);
        }
      }
      drawArm(arm, i, from, tip, t);
    });
    sortFrame = requestAnimationFrame(sortLoop);
  }

  function syncSorting() {
    if (!stage || !reach) return;
    const on = sortingNow();
    stage.classList.toggle('is-sorting', on);
    if (on && !sortFrame) sortFrame = requestAnimationFrame(sortLoop);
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
    // page opens part-way down (she just slides in then). Her arms wait until she is in her place.
    const sully = $('.sully', stage);
    if (sully && (before < 6) !== (n < 6)) {
      arrived = !motion;
      clearTimeout(walkTimer);
      if (motion && before >= 0) sully.classList.add('is-walking');
      walkTimer = setTimeout(() => {
        sully.classList.remove('is-walking');
        arrived = true;
        syncSorting();
      }, motion ? WALK_MS : 0);
    }
    // Scrolled back before the sorting: the pile is whole again.
    if (n < 8) $$('.pe.taken', stage).forEach((el) => el.classList.remove('taken'));
    syncSorting();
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
      if (entry.target === stage) syncSorting();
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
  buildArms();
  layoutMail();
  small.addEventListener('change', () => { buildPile(); buildRain(); layoutMail(); requestUpdate(); });
  window.addEventListener('resize', () => requestAnimationFrame(layoutMail));
  document.addEventListener('visibilitychange', syncSorting);
  applyMotion();
  update();
})();
