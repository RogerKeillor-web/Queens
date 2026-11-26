// The game's score sheet, drawn like a page of lined notebook paper: pen-drawn
// column lines and handwritten numbers. Shared by the table and phone screens.
//
//   Q.scoreSheet({ history, columns, seats, gameWinner })
//     history     array of hand results from the server (oldest first)
//     columns     two entries, left column first: { team: 0|1, lines: ['Us'] }
//                 (lines are the header text; several short lines fit better than one long one)
//     seats       seat list, to turn the dealer's seat number into a name
//     gameWinner  team that has won the game, or -1
//
// Everything is jittered with a seeded random generator, so the sheet looks hand
// made but is identical every time it is redrawn.
(function () {
  const NS = 'http://www.w3.org/2000/svg';
  const W = 600;
  const ROW = 46;          // height of one ruled line
  const HEAD = 96;         // header block above the first line
  const MIN_ROWS = 9;      // keep the page looking like full-length paper
  const X = { margin: 46, hand: 100, dealer: 262, a: 432, end: 588 };
  const INK = '#1f3a8a', RED = '#c0392b', RULE = '#b7cde8', MARGIN = '#e59a9a', PAPER = '#fdfbf3';
  const FONT = "Caveat, 'Segoe Print', 'Bradley Hand', 'Chalkboard SE', 'Comic Sans MS', cursive";

  function rng(seed) {
    let s = seed | 0;
    return function () {
      s = (s + 0x6d2b79f5) | 0;
      let t = Math.imul(s ^ (s >>> 15), 1 | s);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }
  const between = (r, a, b) => a + (b - a) * r();

  function svg(tag, attrs, parent) {
    const n = document.createElementNS(NS, tag);
    for (const k in attrs) n.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(n);
    return n;
  }

  // A line drawn by a slightly unsteady hand.
  function penPath(x1, y1, x2, y2, r, wobble) {
    const len = Math.hypot(x2 - x1, y2 - y1);
    const n = Math.max(2, Math.round(len / 55));
    const j = wobble == null ? 1.3 : wobble;
    let d = 'M' + (x1 + between(r, -j, j)).toFixed(1) + ' ' + (y1 + between(r, -j, j)).toFixed(1);
    for (let i = 1; i <= n; i++) {
      const t = i / n, tm = (i - 0.5) / n;
      const x = x1 + (x2 - x1) * t + between(r, -j, j), y = y1 + (y2 - y1) * t + between(r, -j, j);
      const cx = x1 + (x2 - x1) * tm + between(r, -j * 1.6, j * 1.6), cy = y1 + (y2 - y1) * tm + between(r, -j * 1.6, j * 1.6);
      d += ' Q' + cx.toFixed(1) + ' ' + cy.toFixed(1) + ' ' + x.toFixed(1) + ' ' + y.toFixed(1);
    }
    return d;
  }

  // Ballpoint line: drawn once, then again a little thinner so it looks gone over.
  function pen(parent, x1, y1, x2, y2, r, color, width) {
    svg('path', { d: penPath(x1, y1, x2, y2, r), stroke: color || INK, 'stroke-width': width || 2.4, fill: 'none', 'stroke-linecap': 'round' }, parent);
    svg('path', { d: penPath(x1, y1, x2, y2, r, 1.8), stroke: color || INK, 'stroke-width': (width || 2.4) * 0.5, fill: 'none', 'stroke-linecap': 'round', opacity: '.6' }, parent);
  }

  // A hand-drawn loop (an overshooting circle) around a number.
  function loop(parent, cx, cy, rx, ry, r, color) {
    const pts = [];
    const steps = 30, start = between(r, -0.5, 0.2), turn = Math.PI * between(r, 2.15, 2.4);
    for (let i = 0; i <= steps; i++) {
      const a = start + (turn * i) / steps;
      const grow = 1 + (i / steps) * 0.1;
      pts.push([cx + Math.cos(a) * rx * grow + between(r, -1.4, 1.4), cy + Math.sin(a) * ry * grow + between(r, -1.4, 1.4)]);
    }
    svg('path', { d: 'M' + pts.map((p) => p[0].toFixed(1) + ' ' + p[1].toFixed(1)).join(' L'), stroke: color, 'stroke-width': 2.6, fill: 'none', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }, parent);
  }

  // Handwriting. Each piece is nudged and tilted a little, as real writing is.
  function write(parent, text, x, y, size, o) {
    o = o || {};
    const r = o.r;
    const tilt = o.tilt != null ? o.tilt : between(r, -2.6, 2.6);
    const t = svg('text', {
      x: (x + between(r, -1.5, 1.5)).toFixed(1), y: (y + between(r, -1.5, 1.5)).toFixed(1),
      'font-family': FONT, 'font-size': size, 'font-weight': o.bold ? 700 : 500,
      fill: o.color || INK, 'text-anchor': o.anchor || 'middle',
      transform: 'rotate(' + tilt.toFixed(1) + ' ' + x.toFixed(1) + ' ' + y.toFixed(1) + ')',
    }, parent);
    t.textContent = text;
    return t;
  }

  // Shrink text that would not fit its column (Caveat is narrow: about .4 em per character).
  const fit = (text, max, width) => Math.max(15, Math.min(max, width / (String(text).length * 0.42)));
  const signed = (n) => (n > 0 ? '+' + n : n < 0 ? '−' + Math.abs(n) : '0');

  function scoreSheet(opts) {
    const history = opts.history || [];
    const cols = opts.columns;
    const seats = opts.seats || [];
    const rows = Math.max(MIN_ROWS, history.length + 2);
    const H = HEAD + rows * ROW + 16;
    const r0 = rng(7919 + history.length * 31);
    const colX = [X.dealer, X.a];            // left edge of the two score columns
    const colEnd = [X.a, X.end];
    const mid = (i) => (colX[i] + colEnd[i]) / 2;
    const dealerName = (s) => (seats[s] && seats[s].name) || 'Seat ' + (s + 1);

    const wrap = document.createElement('div');
    wrap.className = 'sheetwrap';
    const scroll = document.createElement('div');
    scroll.className = 'sheetscroll';
    wrap.appendChild(scroll);

    const root = svg('svg', { viewBox: '0 0 ' + W + ' ' + H, class: 'sheet', role: 'img', 'aria-label': 'Score sheet, ' + history.length + (history.length === 1 ? ' hand' : ' hands') + ' played' });
    scroll.appendChild(root);
    svg('rect', { x: 0, y: 0, width: W, height: H, fill: PAPER }, root);

    // ruled lines (printed, so they are straight) and the double red margin
    const ruled = svg('g', { stroke: RULE, 'stroke-width': 1.4 }, root);
    for (let i = 0; i <= rows; i++) svg('line', { x1: 0, x2: W, y1: HEAD + i * ROW, y2: HEAD + i * ROW }, ruled);
    svg('line', { x1: 0, x2: W, y1: 30, y2: 30 }, ruled);
    svg('line', { x1: 0, x2: W, y1: 63, y2: 63 }, ruled);
    const mg = svg('g', { stroke: MARGIN, 'stroke-width': 1.6 }, root);
    svg('line', { x1: X.margin - 4, x2: X.margin - 4, y1: 0, y2: H }, mg);
    svg('line', { x1: X.margin, x2: X.margin, y1: 0, y2: H }, mg);
    // punched holes
    [H * 0.13, H * 0.5, H * 0.87].forEach((y) => svg('circle', { cx: 15, cy: y.toFixed(1), r: 7, fill: '#e9e4d4', stroke: '#d6cfba', 'stroke-width': 1 }, root));

    // hand-drawn column lines
    const cr = rng(101);
    [X.hand, X.dealer, X.a].forEach((x) => pen(root, x, 8, x, H - 10, cr, INK, 2.3));
    pen(root, X.end + 4, 8, X.end + 4, H - 10, cr, INK, 2.3);

    // header: written over the top, then a double underline
    const hr = rng(555);
    write(root, '#', (X.margin + X.hand) / 2, 52, 34, { r: hr, bold: true });
    write(root, 'Dealer', (X.hand + X.dealer) / 2, 52, 34, { r: hr, bold: true });
    cols.forEach((c, i) => {
      const lines = c.lines;
      const size = lines.length > 1 ? 25 : 36;
      lines.forEach((text, k) => {
        const y = lines.length > 1 ? 34 + k * 24 : 52;
        write(root, text, mid(i), y, fit(text, size, colEnd[i] - colX[i] - 18), { r: hr, bold: true });
      });
    });
    pen(root, X.margin + 6, HEAD - 8, X.end, HEAD - 8, hr, INK, 2.6);
    pen(root, X.margin + 8, HEAD - 2, X.end - 4, HEAD - 3, hr, INK, 2);

    // one line per hand
    history.forEach((h, i) => {
      const r = rng(1000 + (h.handNo || i + 1) * 17);
      const base = HEAD + i * ROW + ROW - 12;     // writing sits just above the ruled line
      write(root, String(h.handNo), (X.margin + X.hand) / 2, base, 30, { r });
      const dn = dealerName(h.dealer);
      write(root, dn, (X.hand + X.dealer) / 2, base, fit(dn, 30, X.dealer - X.hand - 14), { r });
      cols.forEach((c, k) => {
        const t = h.teams[c.team];
        // the running total is the big number; what this hand was worth is a small note beside it
        write(root, String(t.total), mid(k) + 14, base, 34, { r, bold: true, color: t.total < 0 ? RED : INK });
        write(root, signed(t.delta), colX[k] + 28, base - 13, 19, { r, color: t.delta < 0 ? RED : '#3b5a9d', tilt: between(r, -9, -3) });
      });
    });

    // the winners get their last total circled
    if (opts.gameWinner != null && opts.gameWinner >= 0 && history.length) {
      const k = cols.findIndex((c) => c.team === opts.gameWinner);
      const last = history[history.length - 1];
      if (k >= 0) {
        const lr = rng(4242);
        const base = HEAD + (history.length - 1) * ROW + ROW - 12;
        const w = String(last.teams[opts.gameWinner].total).length;
        loop(root, mid(k) + 18, base - 11, 10 + w * 8.5, 21, lr, RED);
        write(root, 'Winners!', mid(k) + 14, base + ROW, 32, { r: lr, bold: true, color: RED, tilt: between(lr, -6, -2) });
        pen(root, mid(k) - 38, base + ROW + 8, mid(k) + 66, base + ROW + 6, lr, RED, 2.2);
      }
    }

    // a screen-reader version of the same numbers
    const sr = document.createElement('table');
    sr.className = 'sr-only';
    const cap = document.createElement('caption');
    cap.textContent = 'Score sheet';
    sr.appendChild(cap);
    const hrow = sr.insertRow();
    ['Hand', 'Dealer'].concat(cols.map((c) => c.lines.join(' '))).forEach((t) => { const th = document.createElement('th'); th.textContent = t; hrow.appendChild(th); });
    history.forEach((h) => {
      const row = sr.insertRow();
      [h.handNo, dealerName(h.dealer)].concat(cols.map((c) => h.teams[c.team].total + ' (' + signed(h.teams[c.team].delta) + ')')).forEach((t) => { row.insertCell().textContent = t; });
    });
    wrap.appendChild(sr);

    if (!history.length) {
      const empty = document.createElement('div');
      empty.className = 'sheetempty';
      empty.textContent = 'No hands played yet.';
      wrap.appendChild(empty);
    }

    // open with the latest hands in view
    requestAnimationFrame(() => {
      const ratio = root.getBoundingClientRect().height / H;
      if (ratio > 0) scroll.scrollTop = Math.max(0, (HEAD + (history.length + 1) * ROW) * ratio - scroll.clientHeight);
    });
    return wrap;
  }

  // Notes about a finished game. Everyone sees them; only the scorekeeper (the winning
  // team's most recent dealer) gets the box to write in. Text is always set with
  // textContent, so a note can never inject markup.
  //   opts: { notes, keeperName, canWrite, onAdd(text), onDelete(id), draft: { text } }
  // `draft` lives in the caller, so a half-written note survives the screen being redrawn.
  function notesBlock(opts) {
    const box = document.createElement('section');
    box.className = 'notesblock';
    const h = document.createElement('h3');
    h.textContent = 'Notes';
    box.appendChild(h);
    const notes = opts.notes || [];
    const when = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : d.toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' }); };

    if (notes.length) {
      const ul = document.createElement('ul');
      ul.className = 'notelist';
      notes.forEach((n) => {
        const li = document.createElement('li');
        const txt = document.createElement('div');
        txt.className = 'notetxt';
        txt.textContent = n.text;
        li.appendChild(txt);
        const by = document.createElement('div');
        by.className = 'noteby';
        by.textContent = n.author + ' \u00b7 ' + when(n.at);
        li.appendChild(by);
        if (opts.canWrite) {
          const del = document.createElement('button');
          del.type = 'button';
          del.className = 'notedel';
          del.setAttribute('aria-label', 'Remove this note');
          del.textContent = '\u00d7';
          del.onclick = () => opts.onDelete(n.id);
          li.appendChild(del);
        }
        ul.appendChild(li);
      });
      box.appendChild(ul);
    } else {
      const none = document.createElement('p');
      none.className = 'nonotes';
      none.textContent = 'No notes yet.';
      box.appendChild(none);
    }

    if (opts.canWrite) {
      const ta = document.createElement('textarea');
      ta.className = 'notetext';
      ta.rows = 3;
      ta.maxLength = 1000;
      ta.placeholder = 'Write a note about this game\u2026';
      ta.setAttribute('aria-label', 'New note');
      ta.value = opts.draft.text || '';
      const add = document.createElement('button');
      add.type = 'button';
      add.className = 'btn small';
      add.textContent = 'Add note';
      add.disabled = !ta.value.trim();
      const send = () => { const t = ta.value.trim(); if (t) { opts.onAdd(t); opts.draft.text = ''; ta.value = ''; add.disabled = true; } };
      ta.oninput = () => { opts.draft.text = ta.value; add.disabled = !ta.value.trim(); };
      ta.onkeydown = (e) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); send(); } };
      add.onclick = send;
      const hint = document.createElement('p');
      hint.className = 'notehint';
      hint.textContent = 'You are the scorekeeper: the winning team\u2019s most recent dealer. Everyone can read what you write, and it is saved with the game.';
      box.appendChild(ta);
      box.appendChild(add);
      box.appendChild(hint);
    } else if (opts.keeperName) {
      const hint = document.createElement('p');
      hint.className = 'notehint';
      hint.textContent = opts.keeperName + ', the winning team\u2019s most recent dealer, can add notes.';
      box.appendChild(hint);
    }
    return box;
  }

  window.Q = window.Q || {};
  window.Q.scoreSheet = scoreSheet;
  window.Q.notesBlock = notesBlock;
})();
