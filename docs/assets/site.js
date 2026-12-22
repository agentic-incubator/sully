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

  /* ── Sully's arms: she reads the mail where it lies ─────────── */
  // At cards 8 and 14 three of her tentacles take turns. Each reaches into the gap beside her, picks
  // up a bundle, holds it up to her eye to read the outside, and puts it back down where it was: the
  // letters stay put. They are drawn on the stage, not in her picture, so they can reach that far;
  // each starts behind her head.
  const SORTING = [8, 14];
  const reach = $('.reach');
  const SVG_NS = 'http://www.w3.org/2000/svg';
  const SHOULDERS = [[64, 150], [58, 170], [62, 190]]; // in her picture (240 by 330)
  const LOOKS = [[22, 128], [14, 152], [24, 176]]; // where each arm holds a bundle up to her eye, in her picture
  const ERRAND_MS = 2600; // one trip: reach, pick up, hold it up to read, put it back, back
  const BUNDLE =
    '<use href="#env" x="-26" y="-22" width="44" height="31" transform="rotate(-10)" style="--env:#C4F5F8"/>' +
    '<use href="#env" x="-20" y="-14" width="44" height="31" transform="rotate(6)" style="--env:#FFF6E0"/>';
  const ease = (t) => (t < 0.5 ? 2 * t * t : 1 - ((-2 * t + 2) ** 2) / 2);
  const lerp = (a, b, t) => a + (b - a) * t;
  let geo = null;
  let arms = [];
  let sortFrame = 0;
  let sortStart = 0;
  let arrived = true; // false while Sully is still walking to her place

  // Where things are, in stage pixels. Measured from layout (offsetLeft and friends), so a walk or a
  // wobble in progress does not move the targets.
  function layoutMail() {
    if (!stage || !reach) return;
    const sully = $('.sully', stage);
    const moxie = $('.moxie', stage);
    const counter = $('.counter', stage);
    const k = sully.offsetWidth / 240;
    const left = sully.offsetLeft - sully.offsetWidth / 2;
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
      looks: LOOKS.map(([x, y]) => [left + x * k, sully.offsetTop + y * k]),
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
      return { g, ink, skin, dots, bundle, errand: -1, pick: null, look: null };
    });
    reach.replaceChildren(...arms.map((arm) => arm.g));
  }

  function newErrand(arm, i, errand) {
    arm.errand = errand;
    arm.look = geo.looks[i];
    const along = ((errand * 0.618 + i * 0.37) % 1) - 0.5; // a different spot in the gap each time
    arm.pick = [geo.pickX + along * geo.pickW * 0.6, geo.pickY];
  }

  // Where the tip of an arm is, u of the way through a trip, and how much of a bundle it holds.
  function tripAt(arm, u, rest) {
    const { pick, look } = arm;
    const H = geo.H;
    if (u < 0.2) { // reach down into the gap
      const v = ease(u / 0.2);
      return [lerp(rest[0], pick[0], v), lerp(rest[1], pick[1], v) - Math.sin(Math.PI * v) * 0.04 * H, 0];
    }
    if (u < 0.28) { // pick a bundle up
      const v = (u - 0.2) / 0.08;
      return [pick[0], pick[1] + Math.sin(Math.PI * v) * 0.012 * H, clamp((v - 0.3) / 0.5)];
    }
    if (u < 0.46) { // lift it up to her eye
      const v = ease((u - 0.28) / 0.18);
      return [lerp(pick[0], look[0], v), lerp(pick[1], look[1], v), 1];
    }
    if (u < 0.6) { // read the outside
      const v = (u - 0.46) / 0.14;
      return [look[0] + Math.sin(Math.PI * 2 * v) * 0.006 * H, look[1], 1];
    }
    if (u < 0.78) { // and put it back where it was
      const v = ease((u - 0.6) / 0.18);
      return [lerp(look[0], pick[0], v), lerp(look[1], pick[1], v), 1];
    }
    if (u < 0.84) { // let go
      const v = (u - 0.78) / 0.06;
      return [pick[0], pick[1], 1 - clamp(v)];
    }
    const v = ease((u - 0.84) / 0.16); // and back
    return [lerp(pick[0], rest[0], v), lerp(pick[1], rest[1], v) - Math.sin(Math.PI * v) * 0.03 * H, 0];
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

  /* ── Card 8: a string from each list to its letters ───────────── */
  // Each list on the board has a string to where its letters lie: the drawer, the back room, or both.
  // Measured from layout, like the arms, and drawn again when the window changes size.
  const strings = $('.strings');
  const BACK_ROOM = [425 / 520, 160 / 340]; // the shelf in the back room, in the board's picture
  const STRINGS = [ // which list, where to, how far along the drawer, and when it is drawn
    [0, 'drawer', 0.22, 0.9],
    [1, 'drawer', 0.48, 1.3],
    [1, 'back', 0, 1.5],
    [2, 'drawer', 0.74, 1.7],
  ];
  function layoutStrings() {
    if (!stage || !strings) return;
    const lists = $('.lists', stage);
    const items = lists ? [...lists.children] : [];
    const drawer = $('.drawer', stage);
    const board = $('.board', stage);
    if (items.length < 3 || !drawer || !board) return;
    const W = stage.clientWidth;
    const H = stage.clientHeight;
    const lw = H * 0.004;
    const out = [];
    for (const [i, to, along, delay] of STRINGS) {
      const li = items[i];
      const top = lists.offsetTop + li.offsetTop;
      const left = lists.offsetLeft + li.offsetLeft;
      let x1;
      let y1;
      let x2;
      let y2;
      let cx;
      let cy;
      if (to === 'back') {
        x1 = left + li.offsetWidth - 3;
        y1 = top + li.offsetHeight * 0.5;
        x2 = board.offsetLeft + board.offsetWidth * BACK_ROOM[0];
        y2 = board.offsetTop + board.offsetHeight * BACK_ROOM[1];
        cx = (x1 + x2) / 2;
        cy = Math.max(y1, y2) + H * 0.05;
      } else {
        x1 = left + 3;
        y1 = top + li.offsetHeight * 0.55;
        x2 = drawer.offsetLeft + drawer.offsetWidth * along;
        y2 = drawer.offsetTop + drawer.offsetHeight * 0.3;
        cx = Math.min(x1, x2) - W * 0.02;
        cy = (y1 + y2) / 2;
      }
      const d = `M${x1.toFixed(1)} ${y1.toFixed(1)}Q${cx.toFixed(1)} ${cy.toFixed(1)} ${x2.toFixed(1)} ${y2.toFixed(1)}`;
      out.push(`<path class="string" pathLength="1" d="${d}" stroke-width="${lw.toFixed(2)}" style="--d:${delay}s"/>`);
      for (const [x, y, dl] of [[x1, y1, delay], [x2, y2, delay + 1]]) {
        out.push(`<circle class="string-pin" cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="${(H * 0.007).toFixed(1)}" stroke-width="${(H * 0.0025).toFixed(2)}" style="--d:${dl}s"/>`);
      }
    }
    strings.setAttribute('viewBox', `0 0 ${W} ${H}`);
    strings.innerHTML = out.join('');
  }

  /* ── go ───────────────────────────────────────────────────────── */
  buildPile();
  buildRain();
  buildArms();
  layoutMail();
  layoutStrings();
  if (document.fonts) document.fonts.ready.then(layoutStrings);
  small.addEventListener('change', () => { buildPile(); buildRain(); layoutMail(); layoutStrings(); requestUpdate(); });
  window.addEventListener('resize', () => requestAnimationFrame(() => { layoutMail(); layoutStrings(); }));
  document.addEventListener('visibilitychange', syncSorting);
  applyMotion();
  update();
})();
