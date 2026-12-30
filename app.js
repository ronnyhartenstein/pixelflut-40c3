const $ = id => document.getElementById(id);
const screenCanvas = $('screen'), ctx = screenCanvas.getContext('2d');
const art = document.createElement('canvas');   // the picture as it will be sent
const wall = document.createElement('canvas');  // last snapshot of the server
const MAX_BYTES = 64 << 20;
const LIMITS = [0.25, 0.5, 1, 2, 3, 5, 10, 20, 50, 100, 0];  // Mbit/s, 0 = unlimited
const BUFFERS = [4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, 4096];  // KB
const HOPS = [0.5, 1, 1.5, 2, 3, 5, 10, 15, 30, 60];  // seconds
const size = kb => kb >= 1024 ? (kb / 1024).toFixed(kb % 1024 ? 1 : 0) + ' MB' : Math.round(kb) + ' KB';

let frames = [], delays = [];  // source images of the motif
let out = [];                  // scaled frames as ImageData
let x = 40, y = 40, turns = 0, mirrored = false, running = false, grab = null, shown = 0;

// --- server ----------------------------------------------------------------

async function post(url, body) {
  const r = await fetch(url, { method: 'POST', headers: { 'X-Pixelflut': '1' }, body });
  if (!r.ok) throw new Error(await r.text());
}

// Requests run one after another so that the last change wins.
let queue = Promise.resolve();
const enqueue = job => queue = queue.then(job).catch(e => $('error').textContent = e.message);

const sendConfig = () => {
  const c = JSON.stringify({ x, y, running, conns: +$('conns').value,
    motion: $('motion').value, speed: +$('speed').value, limit: LIMITS[$('limit').value], buffer: BUFFERS[$('buffer').value], hop: HOPS[$('hop').value], front: $('front').checked });
  return enqueue(() => post('/api/config', c));
};

const sendImage = () => {
  if (!out.length) return;
  const q = new URLSearchParams({ w: art.width, h: art.height, order: $('order').value,
    delays: out.map(f => f.delay).join() });
  const body = new Blob(out.map(f => f.data));
  return enqueue(() => post('/api/image?' + q, body));
};

// --- picture ---------------------------------------------------------------

function render(source) {
  const turned = turns % 2 === 1;
  const sw = turned ? source.height : source.width, sh = turned ? source.width : source.height;
  const w = +$('width').value;
  const h = Math.max(1, Math.min(4096, Math.round(w * sh / sw)));

  const one = new OffscreenCanvas(w, h), g = one.getContext('2d');
  g.imageSmoothingEnabled = !$('pixelated').checked;
  g.imageSmoothingQuality = 'high';
  g.translate(w / 2, h / 2);
  if (mirrored) g.scale(-1, 1);
  g.rotate(turns * Math.PI / 2);
  const [dw, dh] = turned ? [h, w] : [w, h];
  g.drawImage(source, -dw / 2, -dh / 2, dw, dh);

  const tiled = $('tile').checked;
  art.width = tiled ? screenCanvas.width : w;
  art.height = tiled ? screenCanvas.height : h;
  const a = art.getContext('2d', { willReadFrequently: true });
  a.clearRect(0, 0, art.width, art.height);
  for (let ty = 0; ty < art.height; ty += h)
    for (let tx = 0; tx < art.width; tx += w) a.drawImage(one, tx, ty);
}

function prepare() {
  if (!frames.length) return;
  $('width').nextElementSibling.value = $('width').value + ' px';
  if ($('tile').checked) x = y = 0;
  render(frames[0]);
  // Drop animation frames if all of them would not fit into one upload.
  const skip = Math.ceil(frames.length * art.width * art.height * 4 / MAX_BYTES) || 1;
  out = [];
  for (let i = 0; i < frames.length; i += skip) {
    render(frames[i]);
    out.push({ data: art.getContext('2d').getImageData(0, 0, art.width, art.height).data,
      delay: delays.slice(i, i + skip).reduce((a, b) => a + b, 0) });
  }
  shown = 0;
  draw();
}

function changed() { prepare(); sendImage(); sendConfig(); }

function setMotif(list, times) {
  frames = list; delays = times; turns = 0; mirrored = false;
  changed();
}

async function decodeFrames(file) {
  if (window.ImageDecoder && file.type && await ImageDecoder.isTypeSupported(file.type)) {
    const decoder = new ImageDecoder({ data: await file.arrayBuffer(), type: file.type });
    await decoder.tracks.ready;
    await decoder.completed;
    const count = Math.min(decoder.tracks.selectedTrack.frameCount, 300);
    const list = [], times = [];
    for (let i = 0; i < count; i++) {
      const { image } = await decoder.decode({ frameIndex: i });
      list.push(await createImageBitmap(image));
      times.push(Math.round((image.duration || 100000) / 1000));
      image.close();
    }
    return [list, times];
  }
  return [[await createImageBitmap(file)], [100]];
}

async function load(file) {
  if (!file) return;
  try {
    const [list, times] = await decodeFrames(file);
    $('width').value = Math.min(list[0].width, 400, screenCanvas.width);
    $('text').value = '';
    setMotif(list, times);
    $('error').textContent = '';
  } catch (e) { $('error').textContent = 'Bild kann nicht gelesen werden: ' + e.message; }
}

function textMotif() {
  const text = $('text').value;
  if (!text) return;
  const c = document.createElement('canvas'), g = c.getContext('2d');
  const font = 'bold 120px system-ui, sans-serif';
  g.font = font;
  c.width = Math.min(4096, Math.ceil(g.measureText(text).width) + 40);
  c.height = 170;
  if ($('boxed').checked) { g.fillStyle = $('bg').value; g.fillRect(0, 0, c.width, c.height); }
  g.font = font;
  g.textBaseline = 'middle';
  g.fillStyle = $('color').value;
  g.fillText(text, 20, c.height / 2 + 6);
  // A new text gets a readable size, not the width of the previous motif.
  if (frames[0]?.dataset?.motif !== 'text') $('width').value = Math.min(c.width, 600, screenCanvas.width);
  c.dataset.motif = 'text';
  setMotif([c], [100]);
}

// --- preview ---------------------------------------------------------------

function draw() {
  ctx.clearRect(0, 0, screenCanvas.width, screenCanvas.height);
  if (wall.dataset.ready) {
    ctx.imageSmoothingEnabled = false;
    ctx.drawImage(wall, 0, 0, screenCanvas.width, screenCanvas.height);
  }
  if (!out.length) return;
  render(frames[Math.min(shown, frames.length - 1)]);
  ctx.drawImage(art, x, y);
  ctx.strokeStyle = '#4ea1ff';
  ctx.setLineDash([8, 6]);
  ctx.lineWidth = 2;
  ctx.strokeRect(x, y, art.width, art.height);
}

function animate() {
  if (frames.length > 1) { shown = (shown + 1) % frames.length; draw(); }
  setTimeout(animate, delays[shown] || 200);
}

async function snapshot() {
  const t = performance.now();
  const r = await fetch('/api/snapshot?step=4');
  if (!r.ok) throw new Error(await r.text());
  const w = +r.headers.get('X-Width'), h = +r.headers.get('X-Height');
  const rgb = new Uint8Array(await r.arrayBuffer());
  const data = new ImageData(w, h);
  for (let i = 0, j = 0; j < rgb.length; i += 4, j += 3) {
    data.data.set(rgb.subarray(j, j + 3), i);
    data.data[i + 3] = 255;
  }
  wall.width = w; wall.height = h;
  wall.getContext('2d').putImageData(data, 0, 0);
  wall.dataset.ready = '1';
  $('wallinfo').textContent = `Stand ${new Date().toLocaleTimeString()} (${Math.round(performance.now() - t)} ms, Viertelauflösung)`;
  draw();
}

async function liveLoop() {
  if ($('live').checked && !document.hidden)
    await snapshot().catch(e => $('wallinfo').textContent = e.message);
  setTimeout(liveLoop, 1000);
}

// --- statistics ------------------------------------------------------------

const history = [];
let last = null;
const num = v => v >= 1e6 ? (v / 1e6).toFixed(1) + ' M' : v >= 1e3 ? (v / 1e3).toFixed(0) + ' k' : v.toFixed(0);

function drawGraph() {
  const c = $('graph'), g = c.getContext('2d');
  c.width = c.clientWidth; c.height = c.clientHeight;
  const peak = Math.max(1, ...history);
  $('peak').textContent = peak.toFixed(0);
  g.beginPath();
  history.forEach((v, i) => {
    const px = c.width - (history.length - 1 - i) * c.width / 239;
    const py = c.height - 2 - v / peak * (c.height - 4);
    i ? g.lineTo(px, py) : g.moveTo(px, py);
  });
  g.strokeStyle = '#4ea1ff'; g.lineWidth = 2; g.stroke();
}

const SLIDERS = ['conns', 'speed', 'limit', 'buffer', 'hop'];

// Jumping is timed in seconds, the other motions in pixels per second.
function showRows() {
  const motion = $('motion').value;
  $('hoprow').hidden = motion !== 'jump';
  $('speedrow').hidden = motion === 'jump';
}

function adopt(s) {
  x = s.config.x; y = s.config.y;
  for (const id of ['conns', 'motion', 'speed']) $(id).value = s.config[id];
  $('limit').value = LIMITS.indexOf(s.config.limit);
  $('buffer').value = BUFFERS.indexOf(s.config.buffer);
  $('hop').value = HOPS.indexOf(s.config.hop);
  $('front').checked = s.config.front;
  showRows();
  SLIDERS.forEach(label);
}

async function poll() {
  try {
    const s = await (await fetch('/api/status')).json();
    if (!last && s.running) adopt(s);  // page reloaded while sending
    const now = performance.now();
    if (last) {
      const dt = (now - last.t) / 1000;
      const mbit = (s.bytes - last.bytes) * 8 / 1e6 / dt;
      const pps = (s.pixels - last.pixels) / dt;
      $('mbit').textContent = mbit.toFixed(1);
      $('pps').textContent = num(pps);
      $('fps').textContent = s.framePixels ? (pps / s.framePixels).toFixed(1) : '0';
      history.push(mbit);
      if (history.length > 240) history.shift();
      drawGraph();
    }
    last = { t: now, bytes: s.bytes, pixels: s.pixels };
    $('active').textContent = s.active;
    $('queued').textContent = size(s.queued / 1024);
    $('total').textContent = s.bytes >= 1e9 ? (s.bytes / 1e9).toFixed(2) + ' GB' : (s.bytes / 1e6).toFixed(0) + ' MB';
    $('neterror').textContent = s.error;
    setRunning(s.running);
    if (s.running && ['bounce', 'jump'].includes($('motion').value) && !grab) { x = s.x; y = s.y; draw(); }
  } catch { $('neterror').textContent = 'Lokaler Dienst nicht erreichbar'; }
  setTimeout(poll, 500);
}

// --- controls --------------------------------------------------------------

function setRunning(on) {
  running = on;
  $('toggle').textContent = on ? '■ Stop' : '▶ Senden';
  $('toggle').classList.toggle('on', on);
}

$('toggle').onclick = () => {
  if (!running && !out.length) { $('error').textContent = 'Erst ein Bild wählen oder Text eingeben'; return; }
  setRunning(!running);
  if (running) sendImage();
  sendConfig();
};

function label(id) {
  const v = $(id).value;
  $(id).nextElementSibling.value = id === 'speed' ? v + ' px/s'
    : id === 'limit' ? (LIMITS[v] ? String(LIMITS[v]).replace('.', ',') + ' Mbit' : 'max')
    : id === 'buffer' ? size(BUFFERS[v])
    : id === 'hop' ? String(HOPS[v]).replace('.', ',') + ' s' : v;
}
for (const id of SLIDERS) {
  $(id).oninput = () => { label(id); sendConfig(); };
  label(id);
}
$('motion').onchange = () => { showRows(); sendConfig(); };
showRows();
$('order').onchange = sendImage;
$('front').onchange = sendConfig;
$('file').onchange = e => load(e.target.files[0]);
document.ondragover = e => e.preventDefault();
document.ondrop = e => { e.preventDefault(); load(e.dataTransfer.files[0]); };
document.onpaste = e => load(e.clipboardData.files[0]);
for (const id of ['text', 'color', 'bg', 'boxed']) $(id).onchange = textMotif;
for (const id of ['width', 'tile', 'pixelated']) $(id).onchange = changed;
$('width').oninput = () => { prepare(); };
$('rotate').onclick = () => { turns = (turns + 1) % 4; changed(); };
$('mirror').onclick = () => { mirrored = !mirrored; changed(); };
$('center').onclick = () => {
  x = Math.round((screenCanvas.width - art.width) / 2);
  y = Math.round((screenCanvas.height - art.height) / 2);
  draw(); sendConfig();
};
$('fit').onclick = () => {
  if (!frames.length) return;
  const f = frames[0], ratio = turns % 2 ? f.height / f.width : f.width / f.height;
  $('width').value = Math.round(Math.min(screenCanvas.width, screenCanvas.height * ratio));
  prepare();
  x = Math.round((screenCanvas.width - art.width) / 2);
  y = Math.round((screenCanvas.height - art.height) / 2);
  draw(); sendImage(); sendConfig();
};

const pointer = e => {
  const r = screenCanvas.getBoundingClientRect();
  return [(e.clientX - r.left) * screenCanvas.width / r.width, (e.clientY - r.top) * screenCanvas.height / r.height];
};
screenCanvas.onpointerdown = e => {
  const [px, py] = pointer(e);
  grab = [px - x, py - y];
  screenCanvas.setPointerCapture(e.pointerId);
};
let lastSent = 0;
screenCanvas.onpointermove = e => {
  if (!grab) return;
  const [px, py] = pointer(e);
  x = Math.round(px - grab[0]);
  y = Math.round(py - grab[1]);
  draw();
  if (performance.now() - lastSent > 100) { lastSent = performance.now(); sendConfig(); }
};
screenCanvas.onpointerup = screenCanvas.onpointercancel = () => { grab = null; sendConfig(); };
screenCanvas.onkeydown = e => {
  const d = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key];
  if (!d) return;
  e.preventDefault();
  const step = e.shiftKey ? 10 : 1;
  x += d[0] * step; y += d[1] * step;
  draw(); sendConfig();
};

$('snap').onclick = () => snapshot().catch(e => $('wallinfo').textContent = e.message);
$('save').onclick = async () => {
  await snapshot();
  const a = document.createElement('a');
  a.href = wall.toDataURL();
  a.download = `pixelflut-${Date.now()}.png`;
  a.click();
};

// Known servers; addresses entered by hand are remembered in the browser.
const SERVERS = ['pxl.z-labor.space:1234', '151.218.12.15:1234'];
const custom = JSON.parse(localStorage.getItem('servers') || '[]');

function listServers(current) {
  const all = [...new Set([...SERVERS, ...custom, ...(current ? [current] : [])])];
  $('servers').replaceChildren(...all.map(a => new Option(a, a, false, a === current)));
}

async function showServer() {
  const r = await fetch('/api/size');
  if (!r.ok) throw new Error(await r.text());
  const s = await r.json();
  screenCanvas.width = s.w;
  screenCanvas.height = s.h;
  $('width').max = s.w;
  $('info').textContent = `${s.target} · ${s.w}×${s.h}`;
  listServers(s.target);
  draw();
}

const unreachable = e => $('info').textContent = 'Server nicht erreichbar: ' + e.message;

async function connect(address) {
  if (!address) return;
  try {
    await post('/api/target', address);
  } catch (e) { $('error').textContent = e.message; return; }
  $('error').textContent = '';
  setRunning(false);
  if (!SERVERS.includes(address) && !custom.includes(address)) {
    custom.push(address);
    localStorage.setItem('servers', JSON.stringify(custom));
  }
  listServers(address);
  delete wall.dataset.ready;  // the old wall belongs to the old server
  $('wallinfo').textContent = '';
  $('info').textContent = `verbinde mit ${address} …`;
  draw();
  await showServer().then(sendImage).catch(unreachable);
}

$('servers').onchange = () => connect($('servers').value);
$('connect').onclick = () => connect($('target').value.trim());
$('target').onkeydown = e => { if (e.key === 'Enter') $('connect').click(); };

$('width').nextElementSibling.value = $('width').value + ' px';
listServers();
showServer().catch(unreachable);
poll();
animate();
liveLoop();
