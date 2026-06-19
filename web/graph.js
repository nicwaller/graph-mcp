'use strict';

// ── Physics constants ────────────────────────────────────────────────────────
const NODE_R     = 36;   // fallback node radius (no sizes set)
const NODE_R_MIN = 18;   // radius for smallest relative node
const NODE_R_MAX = 64;   // radius for largest relative node
const EDGE_LEN     = 180;   // fallback ideal length (no costs set)
const EDGE_LEN_MIN = 80;    // ideal length for lowest-cost edge
const EDGE_LEN_MAX = 360;   // ideal length for highest-cost edge
const K_REP    = 9000;  // node-node repulsion constant (center-to-center, long range)
const K_SEP    = 1.5;   // anti-overlap force per pixel of surface penetration
const K_COLOUR = 2000;  // max extra force from colour similarity (repel) / dissimilarity (attract)
const K_EREP   = 600;   // node-edge repulsion constant
const EREP_R   = 100;   // influence radius for node-edge repulsion (px)
const K_SPR    = 0.05;  // spring attraction constant
const K_GRAV   = 0.008; // gravity toward center
const DAMP     = 0.82;  // velocity damping per tick
const SETTLE   = 0.08;  // kinetic energy threshold to stop
const IDLE_MAX = 200;   // extra ticks after settling

// ── App state ────────────────────────────────────────────────────────────────
let graph = { nodes: [], edges: [] };
const pos = new Map(); // nodeId → { x, y, vx, vy, pinned }
let _minNodeSize = NaN; // updated each tick; NaN means no sizes are set
let _maxNodeSize = NaN;
let selected      = null;  // { type: 'node'|'edge', id } | null
let edgeMode      = null;  // null | 'waiting' | sourceNodeId string
let paused        = false;
let draggingNodeId = null; // nodeId while a drag gesture is in progress
const pinnedNodes = new Set(); // nodeIds permanently anchored against physics

// ── Element references ───────────────────────────────────────────────────────
const svgEl       = document.getElementById('canvas');
const layerEdges  = document.getElementById('edges-layer');
const layerNodes  = document.getElementById('nodes-layer');
const layerLabels = document.getElementById('labels-layer');
const btnDelete   = document.getElementById('btn-delete');
const btnPin      = document.getElementById('btn-pin');
const btnPause    = document.getElementById('btn-pause');
const hintEl      = document.getElementById('hint');
const statusDot   = document.getElementById('conn-status');
const edgeTooltip = document.getElementById('edge-tooltip');
const propSlider  = document.getElementById('prop-slider');
const propLabel   = document.getElementById('prop-label');
const propInput   = document.getElementById('prop-input');
const propValue   = document.getElementById('prop-value');

// ── SVG helpers ──────────────────────────────────────────────────────────────
const SVG_NS = 'http://www.w3.org/2000/svg';

function mksvg(tag, attrs = {}) {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  return el;
}

function setA(el, attrs) {
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
}

function nodeLabel(n) {
  return n.meta?.label || n.id;
}

function nodeRadius(n) {
  const s = parseFloat(n.meta?.size);
  if (isNaN(s) || s <= 0 || isNaN(_minNodeSize) || _maxNodeSize <= _minNodeSize) return NODE_R;
  const t = (s - _minNodeSize) / (_maxNodeSize - _minNodeSize); // 0 = smallest, 1 = largest
  return NODE_R_MIN + t * (NODE_R_MAX - NODE_R_MIN);
}

// Parse any CSS colour string → [r,g,b] 0-255. Returns null if unset or unparseable.
const _colourParseCtx = document.createElement('canvas').getContext('2d');
const _colourCache = new Map();
function parseColour(css) {
  if (!css) return null;
  if (_colourCache.has(css)) return _colourCache.get(css);
  _colourParseCtx.fillStyle = '#000';
  _colourParseCtx.fillStyle = css;
  const hex = _colourParseCtx.fillStyle;
  if (!hex.startsWith('#') || hex.length < 7) { _colourCache.set(css, null); return null; }
  const result = [parseInt(hex.slice(1,3),16), parseInt(hex.slice(3,5),16), parseInt(hex.slice(5,7),16)];
  _colourCache.set(css, result);
  return result;
}

// Returns 0 (identical) to 1 (maximally different), or null if either colour is absent.
function colourDissimilarity(a, b) {
  if (!a || !b) return null;
  const dr = a[0]-b[0], dg = a[1]-b[1], db = a[2]-b[2];
  return Math.sqrt(dr*dr + dg*dg + db*db) / 441; // 441 ≈ max RGB distance
}

function truncate(s, max = 15) {
  return s.length > max ? s.slice(0, max - 1) + '…' : s;
}

function hint(msg) {
  hintEl.textContent = msg;
}

// ── Position management ──────────────────────────────────────────────────────
function initPos(nodeOrId) {
  const id   = typeof nodeOrId === 'string' ? nodeOrId : nodeOrId.id;
  const meta = typeof nodeOrId === 'object' ? nodeOrId.meta : null;
  if (pos.has(id)) return;
  const savedX = parseFloat(meta?.x);
  const savedY = parseFloat(meta?.y);
  if (isFinite(savedX) && isFinite(savedY)) {
    pos.set(id, { x: savedX, y: savedY, vx: 0, vy: 0, pinned: false });
    return;
  }
  const w = svgEl.clientWidth  || 800;
  const h = svgEl.clientHeight || 600;
  const θ = Math.random() * Math.PI * 2;
  const r = 60 + Math.random() * 120;
  pos.set(id, { x: w/2 + Math.cos(θ)*r, y: h/2 + Math.sin(θ)*r, vx: 0, vy: 0, pinned: false });
}

// ── Edge ideal length ────────────────────────────────────────────────────────
// Normalised against the graph's actual cost range so relative differences
// drive layout, not absolute values.
function idealEdgeLen(e, minCost, maxCost) {
  const cost = parseFloat(e.meta?.cost);
  if (isNaN(cost) || cost <= 0 || maxCost <= minCost) return EDGE_LEN;
  const t = (cost - minCost) / (maxCost - minCost); // 0 = closest, 1 = farthest
  return EDGE_LEN_MIN + t * (EDGE_LEN_MAX - EDGE_LEN_MIN);
}

// ── Physics simulation ───────────────────────────────────────────────────────
let simEnergy = Infinity;
let simIdle   = 0;
let simRaf    = null;

function tick() {
  const nodes = graph.nodes;
  if (!nodes.length) return;

  const w  = svgEl.clientWidth  || 800;
  const h  = svgEl.clientHeight || 600;
  for (const n of nodes) initPos(n);

  // Refresh node size stats so nodeRadius() normalises against the current graph
  const allSizes = nodes.map(n => parseFloat(n.meta?.size)).filter(s => isFinite(s) && s > 0);
  _minNodeSize = allSizes.length ? Math.min(...allSizes) : NaN;
  _maxNodeSize = allSizes.length ? Math.max(...allSizes) : NaN;

  // Initialise force accumulators
  const fx = new Map(), fy = new Map();
  for (const n of nodes) { fx.set(n.id, 0); fy.set(n.id, 0); }

  // Pairwise repulsion + colour-based force  O(n²) – fine for small graphs
  for (let i = 0; i < nodes.length; i++) {
    const pi = pos.get(nodes[i].id);
    const ci = parseColour(nodes[i].meta?.colour);
    for (let j = i + 1; j < nodes.length; j++) {
      const pj  = pos.get(nodes[j].id);
      const dx  = pj.x - pi.x, dy = pj.y - pi.y;
      const d2  = dx*dx + dy*dy || 1e-4;
      const d   = Math.sqrt(d2);
      const ux  = dx/d, uy = dy/d;

      // Base repulsion (center-to-center, long range)
      const repF = K_REP / d2;
      fx.set(nodes[i].id, fx.get(nodes[i].id) - repF*ux);
      fy.set(nodes[i].id, fy.get(nodes[i].id) - repF*uy);
      fx.set(nodes[j].id, fx.get(nodes[j].id) + repF*ux);
      fy.set(nodes[j].id, fy.get(nodes[j].id) + repF*uy);

      // Anti-overlap: linear force proportional to actual surface penetration depth
      const minDist = nodeRadius(nodes[i]) + nodeRadius(nodes[j]);
      const penetration = minDist - d;
      if (penetration > 0) {
        const sepF = K_SEP * penetration;
        fx.set(nodes[i].id, fx.get(nodes[i].id) - sepF*ux);
        fy.set(nodes[i].id, fy.get(nodes[i].id) - sepF*uy);
        fx.set(nodes[j].id, fx.get(nodes[j].id) + sepF*ux);
        fy.set(nodes[j].id, fy.get(nodes[j].id) + sepF*uy);
      }

      // Colour force: similar → extra repel (negative), dissimilar → attract (positive)
      // Only applies when both nodes have a colour set.
      const dissim = colourDissimilarity(ci, parseColour(nodes[j].meta?.colour));
      if (dissim !== null) {
        const colF = (dissim - 0.5) * 2 * K_COLOUR / d2; // negative=repel, positive=attract
        fx.set(nodes[i].id, fx.get(nodes[i].id) + colF*ux);
        fy.set(nodes[i].id, fy.get(nodes[i].id) + colF*uy);
        fx.set(nodes[j].id, fx.get(nodes[j].id) - colF*ux);
        fy.set(nodes[j].id, fy.get(nodes[j].id) - colF*uy);
      }
    }
  }

  // Normalise edge costs across the whole graph so relative differences drive layout
  const allCosts = graph.edges.map(e => parseFloat(e.meta?.cost)).filter(c => isFinite(c) && c > 0);
  const minCost  = allCosts.length ? Math.min(...allCosts) : 1;
  const maxCost  = allCosts.length ? Math.max(...allCosts) : 1;

  // Spring attraction along edges — length scales with relative cost
  for (const e of graph.edges) {
    const pa = pos.get(e.from), pb = pos.get(e.to);
    if (!pa || !pb) continue;
    const dx = pb.x - pa.x, dy = pb.y - pa.y;
    const d  = Math.sqrt(dx*dx + dy*dy) || 1;
    const f  = (d - idealEdgeLen(e, minCost, maxCost)) * K_SPR;
    const ux = dx/d, uy = dy/d;
    if (fx.has(e.from)) { fx.set(e.from, fx.get(e.from) + f*ux); fy.set(e.from, fy.get(e.from) + f*uy); }
    if (fx.has(e.to))   { fx.set(e.to,   fx.get(e.to)   - f*ux); fy.set(e.to,   fy.get(e.to)   - f*uy); }
  }

  // Node-edge repulsion: push nodes away from edges they are not incident to.
  // Finds the closest point on each edge segment and applies a repulsion force,
  // preventing nodes from drifting across unrelated edges.
  for (const e of graph.edges) {
    const pa = pos.get(e.from), pb = pos.get(e.to);
    if (!pa || !pb) continue;
    const abx = pb.x - pa.x, aby = pb.y - pa.y;
    const ab2 = abx*abx + aby*aby || 1e-4;

    for (const n of nodes) {
      if (n.id === e.from || n.id === e.to) continue; // incident — skip
      const p = pos.get(n.id);
      // Project p onto segment pa→pb, clamped to [0,1]
      const t  = Math.max(0, Math.min(1, ((p.x-pa.x)*abx + (p.y-pa.y)*aby) / ab2));
      let dx = p.x - (pa.x + t*abx);
      let dy = p.y - (pa.y + t*aby);
      const d = Math.sqrt(dx*dx + dy*dy) || 1;
      if (d >= EREP_R) continue; // outside influence radius
      // Clamp effective distance to NODE_R so the force stays bounded
      // even when a node starts very close to an edge line.
      const dEff = Math.max(d, nodeRadius(n));
      const f = K_EREP / (dEff * dEff);
      fx.set(n.id, fx.get(n.id) + f * dx/d);
      fy.set(n.id, fy.get(n.id) + f * dy/d);
    }
  }

  // Gravity toward canvas center
  const cx = w/2, cy = h/2;
  for (const n of nodes) {
    const p = pos.get(n.id);
    fx.set(n.id, fx.get(n.id) + (cx - p.x) * K_GRAV);
    fy.set(n.id, fy.get(n.id) + (cy - p.y) * K_GRAV);
  }

  // Integrate velocities and positions
  simEnergy = 0;
  for (const n of nodes) {
    const p = pos.get(n.id);
    if (p.pinned) continue;
    p.vx = (p.vx + fx.get(n.id)) * DAMP;
    p.vy = (p.vy + fy.get(n.id)) * DAMP;
    p.x += p.vx;
    p.y += p.vy;
    simEnergy += p.vx*p.vx + p.vy*p.vy;
  }
}

function kickSim() {
  simIdle = 0;
  if (!paused && !simRaf) loop();
}

function loop() {
  tick();
  render();
  simIdle++;
  if (!paused && (simEnergy > SETTLE || simIdle < IDLE_MAX)) {
    simRaf = requestAnimationFrame(loop);
  } else {
    simRaf = null;
  }
}

// ── Edge tooltip ─────────────────────────────────────────────────────────────
function edgeTooltipText(e) {
  const parts = [];
  if (e.meta?.label) parts.push(e.meta.label);
  if (e.meta?.cost)  parts.push(`cost: ${e.meta.cost}`);
  return parts.join(' · ');
}

function showTooltip(text, ev) {
  edgeTooltip.textContent = text;
  edgeTooltip.hidden = false;
  moveTooltip(ev);
}

function moveTooltip(ev) {
  edgeTooltip.style.left = `${ev.clientX + 14}px`;
  edgeTooltip.style.top  = `${ev.clientY - 28}px`;
}

function hideTooltip() {
  edgeTooltip.hidden = true;
}

// ── Rendering ────────────────────────────────────────────────────────────────
function render() {
  const nodeSet = new Set(graph.nodes.map(n => n.id));
  const edgeSet = new Set(graph.edges.map(e => e.id));

  // Remove stale elements from all layers
  for (const el of layerNodes.querySelectorAll('[data-id]')) {
    if (!nodeSet.has(el.dataset.id)) el.remove();
  }
  for (const el of layerEdges.querySelectorAll('[data-id]')) {
    if (!edgeSet.has(el.dataset.id)) el.remove();
  }
  for (const el of layerLabels.querySelectorAll('[data-id]')) {
    if (!nodeSet.has(el.dataset.id)) el.remove();
  }

  // ── Edges (lines only — labels via tooltip) ──
  for (const e of graph.edges) {
    const pa = pos.get(e.from), pb = pos.get(e.to);
    if (!pa || !pb) continue;

    let g = layerEdges.querySelector(`[data-id="${CSS.escape(e.id)}"]`);
    if (!g) {
      g = mksvg('g', { class: 'edge', 'data-id': e.id });
      const hit  = mksvg('line', { class: 'hitarea' });
      const line = mksvg('line', { 'marker-end': 'url(#arrowhead)' });
      g.append(hit, line);
      const eid = e.id;
      g.addEventListener('click',      ev => { ev.stopPropagation(); doSelect('edge', eid); });
      g.addEventListener('mouseenter', ev => {
        const edge = graph.edges.find(x => x.id === eid);
        const txt  = edge ? edgeTooltipText(edge) : '';
        if (txt) showTooltip(txt, ev);
        if (selected?.id !== eid) line.setAttribute('marker-end', 'url(#arrowhead-hov)');
      });
      g.addEventListener('mousemove',  ev => moveTooltip(ev));
      g.addEventListener('mouseleave', () => {
        hideTooltip();
        const markerId = selected?.type === 'edge' && selected?.id === eid ? 'arrowhead-sel' : 'arrowhead';
        line.setAttribute('marker-end', `url(#${markerId})`);
      });
      layerEdges.append(g);
    }

    const hit  = g.querySelector('.hitarea');
    const line = g.querySelector('line:not(.hitarea)');

    const fromNode = graph.nodes.find(n => n.id === e.from);
    const toNode   = graph.nodes.find(n => n.id === e.to);
    const rFrom = nodeRadius(fromNode || {});
    const rTo   = nodeRadius(toNode   || {});
    const dx = pb.x - pa.x, dy = pb.y - pa.y;
    const d  = Math.sqrt(dx*dx + dy*dy) || 1;
    const ux = dx/d, uy = dy/d;
    const x1 = pa.x + ux * rFrom;
    const y1 = pa.y + uy * rFrom;
    const x2 = pb.x - ux * (rTo + 10);
    const y2 = pb.y - uy * (rTo + 10);

    const isSelEdge = selected?.type === 'edge' && selected?.id === e.id;
    setA(hit,  { x1, y1, x2, y2 });
    setA(line, { x1, y1, x2, y2, 'marker-end': `url(#${isSelEdge ? 'arrowhead-sel' : 'arrowhead'})` });
    g.classList.toggle('selected', isSelEdge);
  }

  // ── Nodes (circles only) ──
  for (const n of graph.nodes) {
    const p = pos.get(n.id);
    if (!p) continue;

    let g = layerNodes.querySelector(`[data-id="${CSS.escape(n.id)}"]`);
    if (!g) {
      g = mksvg('g', { class: 'node', 'data-id': n.id });
      g.append(mksvg('circle', { r: NODE_R }));
      const nid = n.id;
      g.addEventListener('click',    ev => { ev.stopPropagation(); onNodeClick(nid); });
      g.addEventListener('dblclick', ev => { ev.stopPropagation(); startEdit(nid); });
      makeDraggable(g, nid);
      layerNodes.append(g);
    }

    const circle = g.querySelector('circle');
    circle.setAttribute('r', nodeRadius(n));
    if (n.meta?.colour) {
      const rgb = parseColour(n.meta.colour);
      if (rgb) {
        const [r, g2, b] = rgb;
        // Dark-mode pattern: colour accent as stroke, very dark tint as fill
        const fill = `rgb(${Math.round(r*.18+13*.82)},${Math.round(g2*.18+17*.82)},${Math.round(b*.18+23*.82)})`;
        circle.style.setProperty('--node-fill',   fill);
        circle.style.setProperty('--node-stroke', n.meta.colour);
        circle.style.setProperty('--node-hover',  n.meta.colour);
      }
    } else {
      circle.style.removeProperty('--node-fill');
      circle.style.removeProperty('--node-stroke');
      circle.style.removeProperty('--node-hover');
    }

    g.setAttribute('transform', `translate(${p.x.toFixed(1)},${p.y.toFixed(1)})`);
    g.classList.toggle('selected',    selected?.type === 'node' && selected?.id === n.id);
    g.classList.toggle('edge-source', edgeMode === n.id);
    g.classList.toggle('pinned',      pinnedNodes.has(n.id));

    // ── Node label in top layer ──
    let lbl = layerLabels.querySelector(`[data-id="${CSS.escape(n.id)}"]`);
    if (!lbl) {
      lbl = mksvg('foreignObject', { 'data-id': n.id, 'pointer-events': 'none' });
      const div = document.createElement('div');
      div.className = 'node-label';
      lbl.appendChild(div);
      layerLabels.append(lbl);
    }
    const r = nodeRadius(n);
    const fw = Math.max(r * 2.4, 70);
    const fh = Math.max(r * 2.4, 50);
    setA(lbl, {
      x: (p.x - fw / 2).toFixed(1),
      y: (p.y - fh / 2).toFixed(1),
      width: fw.toFixed(1),
      height: fh.toFixed(1),
    });
    lbl.querySelector('div').textContent = nodeLabel(n);
  }
}

// ── Property slider ──────────────────────────────────────────────────────────
let _sliderTimer = null;

function updatePropSlider() {
  if (selected?.type === 'node') {
    const n = graph.nodes.find(n => n.id === selected.id);
    if (!n) { propSlider.hidden = true; return; }
    propLabel.textContent = 'Size';
    const val = parseFloat(n.meta?.size);
    propInput.value = isNaN(val) || val <= 0 ? 5 : Math.max(1, Math.min(10, val));
    propValue.textContent = propInput.value;
    propSlider.hidden = false;
  } else if (selected?.type === 'edge') {
    const e = graph.edges.find(e => e.id === selected.id);
    if (!e) { propSlider.hidden = true; return; }
    propLabel.textContent = 'Cost';
    const val = parseFloat(e.meta?.cost);
    propInput.value = isNaN(val) || val <= 0 ? 5 : Math.max(1, Math.min(10, val));
    propValue.textContent = propInput.value;
    propSlider.hidden = false;
  } else {
    propSlider.hidden = true;
  }
}

function commitPropSlider() {
  const val = propInput.value;
  if (selected?.type === 'node') {
    const n = graph.nodes.find(n => n.id === selected.id);
    if (n) apiPost('/api/nodes', { id: n.id, meta: { ...(n.meta || {}), size: val } });
  } else if (selected?.type === 'edge') {
    const e = graph.edges.find(e => e.id === selected.id);
    if (e) apiPost('/api/edges', { id: e.id, from: e.from, to: e.to, meta: { ...(e.meta || {}), cost: val } });
  }
}

propInput.addEventListener('input', () => {
  propValue.textContent = propInput.value;
  // Live preview: mutate local graph state so render() reflects the change immediately
  if (selected?.type === 'node') {
    const n = graph.nodes.find(n => n.id === selected.id);
    if (n) { n.meta = { ...(n.meta || {}), size: propInput.value }; kickSim(); render(); }
  } else if (selected?.type === 'edge') {
    const e = graph.edges.find(e => e.id === selected.id);
    if (e) { e.meta = { ...(e.meta || {}), cost: propInput.value }; kickSim(); }
  }
  clearTimeout(_sliderTimer);
  _sliderTimer = setTimeout(commitPropSlider, 300);
});

// ── Selection ────────────────────────────────────────────────────────────────
function updatePinButton() {
  const isNode = selected?.type === 'node';
  btnPin.disabled = !isNode;
  btnPin.textContent = isNode && pinnedNodes.has(selected.id) ? '[P]unpin' : '[P]in';
  btnPin.classList.toggle('active', isNode && pinnedNodes.has(selected.id));
}

function doSelect(type, id) {
  selected = { type, id };
  btnDelete.disabled = false;
  updatePinButton();
  updatePropSlider();
  render();
}

function deselect() {
  if (edgeMode) {
    edgeMode = null;
    hint('');
    render();
    return;
  }
  if (selected) {
    selected = null;
    btnDelete.disabled = true;
    updatePinButton();
    updatePropSlider();
    render();
  }
}

// ── Node click / edge mode ───────────────────────────────────────────────────
function onNodeClick(id) {
  if (!edgeMode) {
    doSelect('node', id);
    return;
  }
  if (edgeMode === 'waiting') {
    edgeMode = id;
    const n = graph.nodes.find(n => n.id === id);
    hint(`Source: "${truncate(nodeLabel(n || {id}), 20)}" — now click target node`);
    render();
    return;
  }
  if (edgeMode !== id) {
    apiPost('/api/edges', { id: `e-${Date.now()}`, from: edgeMode, to: id, meta: {} });
  }
  edgeMode = null;
  hint('');
}

// ── Dragging ─────────────────────────────────────────────────────────────────
function makeDraggable(g, nodeId) {
  g.addEventListener('mousedown', ev => {
    if (ev.button !== 0) return;
    ev.preventDefault();
    ev.stopPropagation(); // prevent canvas deselect

    const p = pos.get(nodeId);
    if (!p || edgeMode) return; // in edge mode, let click handle it

    p.pinned = true;
    draggingNodeId = nodeId;
    let ox = ev.clientX, oy = ev.clientY;

    const onMove = e => {
      p.x += e.clientX - ox;
      p.y += e.clientY - oy;
      ox = e.clientX; oy = e.clientY;
      kickSim();
      render();
    };
    const onUp = () => {
      p.pinned = pinnedNodes.has(nodeId); // restore persistent pin; clear if not pinned
      p.vx = 0; p.vy = 0;
      if (p.pinned) {
        const node = graph.nodes.find(n => n.id === nodeId);
        if (node) apiPost('/api/nodes', { id: nodeId, meta: { ...(node.meta || {}), x: String(Math.round(p.x)), y: String(Math.round(p.y)) } });
      }
      draggingNodeId = null;
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup',   onUp);
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup',   onUp);
  });
}

// ── Inline label editing ─────────────────────────────────────────────────────
function startEdit(nodeId) {
  const node = graph.nodes.find(n => n.id === nodeId);
  if (!node) return;
  const p = pos.get(nodeId);
  if (!p) return;

  // Convert SVG position to screen position
  const pt  = svgEl.createSVGPoint();
  pt.x = p.x; pt.y = p.y;
  const screen = pt.matrixTransform(svgEl.getScreenCTM());

  const inp = document.createElement('input');
  inp.type = 'text';
  inp.value = nodeLabel(node);
  inp.className = 'label-editor';
  Object.assign(inp.style, {
    position: 'fixed',
    left:   `${screen.x - 60}px`,
    top:    `${screen.y - 15}px`,
    width:  '120px',
    zIndex: 200,
  });
  document.body.appendChild(inp);
  inp.focus();
  inp.select();

  let done = false;
  const commit = () => {
    if (done) return;
    done = true;
    const v    = inp.value.trim();
    const meta = { ...(node.meta || {}) };
    if (v && v !== node.id) meta.label = v; else delete meta.label;
    inp.remove();
    if (v !== nodeLabel(node)) apiPost('/api/nodes', { id: nodeId, meta });
  };
  inp.addEventListener('blur', commit);
  inp.addEventListener('keydown', e => {
    if (e.key === 'Enter')  { e.preventDefault(); commit(); }
    if (e.key === 'Escape') { done = true; inp.remove(); }
  });
}

// ── API helpers ──────────────────────────────────────────────────────────────
function apiPost(url, body) {
  return fetch(url, {
    method:  'POST',
    headers: { 'Content-Type': 'application/json' },
    body:    JSON.stringify(body),
  }).catch(console.error);
}

function apiDelete(url) {
  return fetch(url, { method: 'DELETE' }).catch(console.error);
}

// ── SSE connection ───────────────────────────────────────────────────────────
function connectSSE() {
  statusDot.className = 'status-dot disconnected';
  const es = new EventSource('/events');

  es.onopen = () => {
    statusDot.className = 'status-dot connected';
  };
  es.onmessage = e => {
    const incoming = JSON.parse(e.data);
    // Remove positions for deleted nodes
    const alive = new Set(incoming.nodes.map(n => n.id));
    for (const id of pos.keys()) {
      if (!alive.has(id)) pos.delete(id);
    }
    // Sync pin state from server-side meta
    pinnedNodes.clear();
    for (const n of incoming.nodes) {
      if (n.meta?.pinned === 'true') pinnedNodes.add(n.id);
      initPos(n); // ensure entry exists (seeds from meta.x/y if present)
      const p = pos.get(n.id);
      if (p) p.pinned = pinnedNodes.has(n.id);
    }
    graph = incoming;
    if (!_sliderTimer) updatePropSlider(); // refresh slider unless user is mid-drag
    if (paused) {
      render();
    } else {
      kickSim();
    }
  };
  es.onerror = () => {
    statusDot.className = 'status-dot disconnected';
    es.close();
    setTimeout(connectSSE, 2000);
  };
}

// ── Toolbar ──────────────────────────────────────────────────────────────────
svgEl.addEventListener('click', deselect);

document.getElementById('btn-add-node').addEventListener('click', () => {
  apiPost('/api/nodes', { id: `node-${Date.now()}`, meta: { label: 'New Node' } });
});

document.getElementById('btn-add-edge').addEventListener('click', () => {
  selected = null;
  btnDelete.disabled = true;
  edgeMode = 'waiting';
  hint('Click the source node…');
  render();
});

btnDelete.addEventListener('click', () => {
  if (!selected) return;
  if (selected.type === 'node') {
    apiDelete(`/api/nodes/${encodeURIComponent(selected.id)}`);
  } else {
    apiDelete(`/api/edges/${encodeURIComponent(selected.id)}`);
  }
  selected = null;
  btnDelete.disabled = true;
});

function togglePin(id) {
  const p    = pos.get(id);
  const node = graph.nodes.find(n => n.id === id);
  if (!node) return;
  const nowPinned = !pinnedNodes.has(id);
  if (nowPinned) {
    pinnedNodes.add(id);
    if (p) p.pinned = true;
  } else {
    pinnedNodes.delete(id);
    if (p) { p.pinned = false; p.vx = 0; p.vy = 0; }
    kickSim();
  }
  const meta = { ...(node.meta || {}) };
  if (nowPinned) {
    meta.pinned = 'true';
    if (p) { meta.x = String(Math.round(p.x)); meta.y = String(Math.round(p.y)); }
  } else {
    delete meta.pinned;
    delete meta.x;
    delete meta.y;
  }
  apiPost('/api/nodes', { id, meta });
  updatePinButton();
  render();
}

btnPin.addEventListener('click', () => {
  if (!selected || selected.type !== 'node') return;
  togglePin(selected.id);
});

btnPause.addEventListener('click', () => {
  paused = !paused;
  btnPause.textContent = paused ? 'Resume' : 'Pause';
  btnPause.classList.toggle('active', paused);
  if (!paused) kickSim();
});


document.addEventListener('keydown', e => {
  if (e.target.closest('input, textarea')) return;
  if (e.key === 'p' || e.key === 'P') {
    const id = draggingNodeId ?? (selected?.type === 'node' ? selected.id : null);
    if (id) togglePin(id);
  }
});

// ── Boot ─────────────────────────────────────────────────────────────────────
connectSSE();
kickSim();
