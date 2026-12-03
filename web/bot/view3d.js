"use strict";
// ---------------------------------------------------------------- 3D view
// The area in WebGL with a free camera, for building: fly around it (W A S D, Space / E up, Q / C down; or the wheel,
// and two fingers on a phone), drag to look. Pointing at a block picks it with a ray, planned blocks included, so you
// build on what you planned the same as on real blocks. Shift + drag (or Box) spans a box between two blocks you
// point at; the wheel while dragging makes it taller or lower. Planning and building work as on the map.
// (Uses the globals of the page's main script: A, S, plan, view, buildMode, buildTool, ...)
const glCv = $("glCv");
let V3 = null;                                       // the GL state, made the first time it's shown
const cam3 = { x: 0, y: 80, z: 0, yaw: 0, pitch: -0.4, placed: false };
const keys3 = new Set();
let boxShape = "solid";                              // a box: solid, hollow (a shell) or walls (no floor or roof)
let box3 = null;                                     // the box being dragged: { a, b, erase, up }
let hover3 = null, hit3 = null;                      // what the pointer is at: the target, and the block hit
const FOV = 70 * Math.PI / 180;

// ---- small matrix helpers (column-major, like GL)
function perspective(fovy, aspect, near, far) {
  const f = 1 / Math.tan(fovy / 2), nf = 1 / (near - far);
  return new Float32Array([f / aspect, 0, 0, 0, 0, f, 0, 0, 0, 0, (far + near) * nf, -1, 0, 0, 2 * far * near * nf, 0]);
}
function mul4(a, b) {
  const o = new Float32Array(16);
  for (let c = 0; c < 4; c++) for (let r = 0; r < 4; r++) {
    let s = 0;
    for (let k = 0; k < 4; k++) s += a[k * 4 + r] * b[c * 4 + k];
    o[c * 4 + r] = s;
  }
  return o;
}
function camBasis() {
  const cp = Math.cos(cam3.pitch), f = [Math.sin(cam3.yaw) * cp, Math.sin(cam3.pitch), Math.cos(cam3.yaw) * cp];
  const r = [-Math.cos(cam3.yaw), 0, Math.sin(cam3.yaw)];
  const u = [r[1] * f[2] - r[2] * f[1], r[2] * f[0] - r[0] * f[2], r[0] * f[1] - r[1] * f[0]];
  return { f, r, u };
}
function viewMatrix(eye) {   // lookAt along the camera's basis
  const { f, r, u } = camBasis();
  return new Float32Array([r[0], u[0], -f[0], 0, r[1], u[1], -f[1], 0, r[2], u[2], -f[2], 0,
    -(r[0] * eye[0] + r[1] * eye[1] + r[2] * eye[2]), -(u[0] * eye[0] + u[1] * eye[1] + u[2] * eye[2]), f[0] * eye[0] + f[1] * eye[1] + f[2] * eye[2], 1]);
}

// ---- GL setup
const VS = `#version 300 es
in vec3 aPos; in vec2 aUV; in vec3 aL;
uniform mat4 uMVP; uniform vec3 uOff; uniform float uSub; uniform vec3 uTint; uniform vec3 uEye;
out vec2 vUV; out vec3 vCol; out float vDist;
float br(float l) { float f = 1.0 - l / 15.0; return (1.0 - f) / (f * 3.0 + 1.0) * 0.85 + 0.15; }   // (a bit brighter in the dark than the game, to build in caves)
void main() {
  vec3 p = aPos + uOff;
  gl_Position = uMVP * vec4(p, 1.0);
  vUV = aUV;
  vCol = max(br(max(0.0, aL.x - uSub)) * uTint, br(aL.y) * vec3(1.05, 0.88, 0.66)) * aL.z;
  vDist = length(p - uEye);
}`;
const FS = `#version 300 es
precision mediump float;
in vec2 vUV; in vec3 vCol; in float vDist;
uniform sampler2D uTex; uniform float uAlpha; uniform vec3 uFog; uniform float uFar;
out vec4 o;
void main() {
  vec4 t = texture(uTex, vUV);
  if (t.a < (uAlpha < 1.0 ? 0.05 : 0.4)) discard;
  float fog = clamp((vDist - uFar * 0.6) / (uFar * 0.4), 0.0, 1.0);
  o = vec4(mix(t.rgb * vCol, uFog, fog), uAlpha < 1.0 ? uAlpha : t.a);
}`;
const FLAT_VS = `#version 300 es
in vec3 aPos; uniform mat4 uMVP; uniform vec3 uOff;
void main() { gl_Position = uMVP * vec4(aPos + uOff, 1.0); }`;
const COL_VS = `#version 300 es
in vec3 aPos; in vec3 aL; uniform mat4 uMVP; uniform vec3 uOff; out vec3 vCol;
void main() { gl_Position = uMVP * vec4(aPos + uOff, 1.0); vCol = aL; }`;
const COL_FS = `#version 300 es
precision mediump float; in vec3 vCol; out vec4 o; void main() { o = vec4(vCol, 1.0); }`;
const FLAT_FS = `#version 300 es
precision mediump float; uniform vec4 uColor; out vec4 o; void main() { o = uColor; }`;

function compile(gl, vs, fs) {
  const p = gl.createProgram();
  for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) {
    const s = gl.createShader(type);
    gl.shaderSource(s, src); gl.compileShader(s);
    if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(s));
    gl.attachShader(p, s);
  }
  gl.linkProgram(p);
  if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p));
  const u = {}, n = gl.getProgramParameter(p, gl.ACTIVE_UNIFORMS);
  for (let i = 0; i < n; i++) { const name = gl.getActiveUniform(p, i).name; u[name] = gl.getUniformLocation(p, name); }
  return { p, u, aPos: gl.getAttribLocation(p, "aPos"), aUV: gl.getAttribLocation(p, "aUV"), aL: gl.getAttribLocation(p, "aL") };
}

const GLATLAS = 1024, GLTILES = GLATLAS / 16;
function initGL() {
  const gl = glCv.getContext("webgl2", { antialias: false, alpha: false });
  if (!gl) return null;
  const V = { gl, prog: compile(gl, VS, FS), flat: compile(gl, FLAT_VS, FLAT_FS), col: compile(gl, COL_VS, COL_FS), tiles: new Map(), pixels: new Uint8Array(GLATLAS * GLATLAS * 4) };
  V.tex = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, V.tex);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, GLATLAS, GLATLAS, 0, gl.RGBA, gl.UNSIGNED_BYTE, V.pixels);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
  return V;
}

// tile: the atlas cell with a block's top (side 0) or side (1) texture, drawn on first use
// plant: a see-through picture for plants and other small things (the map's own textures are filled squares),
// 16 x 16, top row first; null: use the block's ordinary texture
function plant(id, meta) {
  const px = new Array(256).fill(null);
  const put = (x, y, c, v = 1) => { x = Math.round(x); y = Math.round(y); if (x >= 0 && y >= 0 && x < 16 && y < 16) px[y * 16 + x] = [c[0] * v, c[1] * v, c[2] * v, 1]; };
  const n = (a, b, s = 0) => hash(a, b, id * 13 + s, meta);
  const blob = (cx, cy, r, c, holes = 0) => { for (let y = 0; y < 16; y++) for (let x = 0; x < 16; x++) if (Math.hypot(x - cx, y - cy) <= r && n(x, y, 5) >= holes) put(x, y, c, 0.8 + n(x, y) * 0.35); };
  const stem = (x, y0, y1, c) => { for (let y = y0; y <= y1; y++) put(x, y, c, 0.85 + n(x, y) * 0.2); };
  const GREEN = [96, 160, 56], BROWN = [120, 86, 44];
  switch (id) {
    case 31:
      if (meta === 0) return plant(32, 0);   // a dead shrub
      for (let b = 0; b < 9; b++) {          // blades of grass (a fern's are fronds)
        const x0 = 1 + n(b, 0, 1) * 14, h = 6 + n(b, 1, 1) * 9, lean = (n(b, 2, 1) - 0.5) * 5;
        for (let t = 0; t <= h; t++) {
          put(x0 + lean * t / h, 15 - t, meta === 2 ? [70, 130, 50] : GREEN, 0.75 + n(b, t) * 0.4);
          if (meta === 2 && t % 3 === 1 && t > 2) { put(x0 + lean * t / h - 1, 15 - t + 1, [70, 130, 50], 0.8); put(x0 + lean * t / h + 1, 15 - t + 1, [70, 130, 50], 0.8); }
        }
      }
      break;
    case 32: {   // a dead bush: dry twigs
      stem(8, 10, 15, BROWN);
      for (const [dx, dy, len] of [[-1, -1, 6], [1, -1, 6], [-1, -2, 4], [1, -2, 5], [0, -1, 4]])
        for (let t = 1; t <= len; t++) put(8 + dx * t * 0.8, 10 + dy * t * 0.8, BROWN, 0.8 + n(t, dx) * 0.3);
      break;
    }
    case 6:   // a sapling: a stem and a tuft of leaves (spruce darker, birch lighter)
      stem(7, 9, 15, BROWN); stem(8, 10, 15, BROWN);
      blob(7.5, 6, 4.6, (meta & 3) === 1 ? [40, 80, 40] : (meta & 3) === 2 ? [110, 160, 70] : [60, 120, 40], 0.18);
      break;
    case 37: case 38: {   // dandelion, rose
      stem(8, 7, 15, GREEN); put(7, 12, GREEN); put(6, 11, GREEN); put(9, 11, GREEN); put(10, 10, GREEN);
      const c = id === 37 ? [240, 215, 40] : [205, 30, 30];
      blob(8, 5, 2.6, c); put(8, 5, id === 37 ? [200, 150, 20] : [140, 20, 20]);
      break;
    }
    case 39: case 40:   // mushrooms
      stem(7, 11, 15, [225, 215, 195]); stem(8, 11, 15, [225, 215, 195]);
      for (let y = 7; y <= 10; y++) for (let x = 4 + (y === 7 ? 1 : 0); x <= 11 - (y === 7 ? 1 : 0); x++)
        put(x, y, id === 39 ? [150, 110, 80] : (n(x, y, 2) < 0.15 ? [240, 240, 240] : [200, 30, 30]), 0.9 + n(x, y) * 0.15);
      break;
    case 59: {   // wheat: taller and yellower as it grows
      const g = Math.min(7, meta) / 7, c = [96 + (200 - 96) * g, 160 + (180 - 160) * g, 56 + (60 - 56) * g], h = 3 + Math.min(7, meta) * 1.6;
      for (const x of [2, 5, 8, 11, 14]) { stem(x, Math.round(15 - h), 15, c); if (meta >= 7) put(x, Math.round(15 - h) - 1, [210, 170, 70]); }
      break;
    }
    case 83:   // sugar canes
      for (const x of [3, 8, 12]) for (let y = 0; y < 16; y++) put(x, y, y % 5 === 0 ? [100, 150, 70] : [150, 200, 100], 0.9 + n(x, y) * 0.15);
      break;
    case 50: case 75: case 76:   // torches
      stem(7, 6, 15, [130, 95, 55]); stem(8, 6, 15, [110, 80, 45]);
      for (const [x, y, c] of [[7, 5, 0], [8, 5, 0], [7, 4, 1], [8, 4, 1], [7, 3, 2]])
        put(x, y, id === 50 ? [[255, 220, 90], [255, 170, 40], [255, 240, 160]][c] : id === 76 ? [230, 30, 20] : [90, 20, 20]);
      break;
    case 51:   // fire
      for (let x = 0; x < 16; x++) { const h = 6 + n(x, 0, 3) * 10; for (let t = 0; t < h; t++) put(x, 15 - t, t > h - 3 ? [255, 220, 80] : [240, 110 + t * 6, 20], 0.85 + n(x, t) * 0.2); }
      break;
    default: return null;
  }
  return px.map(p => p || [0, 0, 0, 0]);
}
const FLAT3 = new Set([27, 28, 66, 55, 70, 72]);   // lie flat on the ground: rails, redstone, pressure plates
function tile(id, meta, side) {
  const pl = side === 1 && SMALL.has(id) ? plant(id, meta) : null;
  const k = id * 64 + (pl ? 32 + (meta & 15) : (id === 35 || id === 17 ? meta & 15 : 0) * 2 + side);
  let t = V3.tiles.get(k);
  if (t !== undefined) return t;
  t = V3.tiles.size;
  if (t >= GLTILES * GLTILES) return 0;
  V3.tiles.set(k, t);
  const src = pl || faceTex(id, meta, side, 16), tx = (t % GLTILES) * 16, ty = Math.floor(t / GLTILES) * 16, buf = new Uint8Array(16 * 16 * 4);
  src.forEach((p, i) => { buf[i * 4] = p[0]; buf[i * 4 + 1] = p[1]; buf[i * 4 + 2] = p[2]; buf[i * 4 + 3] = p[3] * 255; });
  const gl = V3.gl;
  gl.bindTexture(gl.TEXTURE_2D, V3.tex);
  gl.texSubImage2D(gl.TEXTURE_2D, 0, tx, ty, 16, 16, gl.RGBA, gl.UNSIGNED_BYTE, buf);
  return t;
}

// ---- meshes
// a growing list of quads: 4 corners each (position, texture, light), drawn as two triangles
class Quads {
  constructor() { this.v = new Float32Array(32 * 1024); this.n = 0; }
  // corners: 12 numbers; t: atlas tile; v0, v1: the texture's rows (0 top .. 1 bottom) for the face's top and bottom
  add(c, t, sky, blk, shade, v0 = 0, v1 = 1) {
    if ((this.n + 1) * 32 > this.v.length) { const w = new Float32Array(this.v.length * 2); w.set(this.v); this.v = w; }
    const e = 0.5 / GLATLAS, s = 16 / GLATLAS - 2 * e, tx = (t % GLTILES) * 16 / GLATLAS + e, ty = Math.floor(t / GLTILES) * 16 / GLATLAS + e;
    const v = this.v, o = this.n * 32, U = [0, 0, 1, 1], W = [v1, v0, v0, v1];
    for (let i = 0; i < 4; i++) {
      const k = o + i * 8;
      v[k] = c[i * 3]; v[k + 1] = c[i * 3 + 1]; v[k + 2] = c[i * 3 + 2];
      v[k + 3] = tx + U[i] * s; v[k + 4] = ty + W[i] * s; v[k + 5] = sky; v[k + 6] = blk; v[k + 7] = shade;
    }
    this.n++;
  }
  upload(gl, old) {
    if (old) { gl.deleteBuffer(old.vb); gl.deleteBuffer(old.ib); }
    const vb = gl.createBuffer(), ib = gl.createBuffer(), idx = new Uint32Array(this.n * 6);
    for (let q = 0, j = 0; q < this.n; q++, j += 6) { const b = q * 4; idx[j] = b; idx[j + 1] = b + 1; idx[j + 2] = b + 2; idx[j + 3] = b; idx[j + 4] = b + 2; idx[j + 5] = b + 3; }
    gl.bindBuffer(gl.ARRAY_BUFFER, vb); gl.bufferData(gl.ARRAY_BUFFER, this.v.subarray(0, this.n * 32), gl.STATIC_DRAW);
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ib); gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, idx, gl.STATIC_DRAW);
    return { vb, ib, count: this.n * 6 };
  }
}
// the six faces of a box: [dx, dy, dz, shade, top/side texture, corners(x0, y0, z0, x1, y1, z1)]
const FACES = [
  [1, 0, 0, 0.6, 1, (a, b, c, d, e, f) => [d, b, c, d, e, c, d, e, f, d, b, f]],
  [-1, 0, 0, 0.6, 1, (a, b, c, d, e, f) => [a, b, f, a, e, f, a, e, c, a, b, c]],
  [0, 1, 0, 1, 0, (a, b, c, d, e, f) => [a, e, c, a, e, f, d, e, f, d, e, c]],
  [0, -1, 0, 0.5, 0, (a, b, c, d, e, f) => [a, b, c, d, b, c, d, b, f, a, b, f]],
  [0, 0, 1, 0.8, 1, (a, b, c, d, e, f) => [d, b, f, d, e, f, a, e, f, a, b, f]],
  [0, 0, -1, 0.8, 1, (a, b, c, d, e, f) => [a, b, c, a, e, c, d, e, c, d, b, c]],
];
const OPAQUE3 = new Uint8Array(256);
for (let id = 1; id < 256; id++) OPAQUE3[id] = id === 255 || id === 254 || (!CLEAR[id] && id !== 44 && id !== 78) ? 1 : 0;
const opaque3 = id => id < 0 || OPAQUE3[id] === 1;

function meshArea(a) {
  const solid = new Quads(), wet = new Quads();
  const { sx, sy, sz } = a, ids = a.ids, at = (x, y, z) => (y * sz + z) * sx + x;
  const nb = (x, y, z) => {   // the block next door: -1 past the box's sides and bottom (drawn like a cut), 0 above it
    if (y >= sy) return 0;
    if (x < 0 || z < 0 || y < 0 || x >= sx || z >= sz) return -1;
    return ids[at(x, y, z)];
  };
  const lightOf = (x, y, z) => {
    if (y >= sy) return [15, 0];
    if (x < 0 || z < 0 || y < 0 || x >= sx || z >= sz) return [10, 0];
    const l = a.light[at(x, y, z)];
    return [l >> 4, l & 15];
  };
  for (let y = 0; y < sy; y++) for (let z = 0; z < sz; z++) for (let x = 0; x < sx; x++) {
    const i = at(x, y, z), id = ids[i];
    if (id === 0 || id === 254) continue;
    const meta = a.meta[i];
    if (WATER.has(id)) {   // the top a bit lower, and only the sides that face air
      const top = nb(x, y + 1, z), h = WATER.has(top) ? 1 : 0.875;
      for (const [dx, dy, dz, shade, side, corners] of FACES) {
        const n = nb(x + dx, y + dy, z + dz);
        if (WATER.has(n) || n === -1 || opaque3(n) && !(dy === 1 && h < 1)) continue;
        const [sk, bl] = dy === 1 ? lightOf(x, y + 1, z) : lightOf(x + dx, y + dy, z + dz);
        wet.add(corners(x, y, z, x + 1, y + h, z + 1), tile(id, meta, side), sk, bl, shade);
      }
      continue;
    }
    if (FLAT3.has(id)) {   // a picture on the ground
      const [sk, bl] = lightOf(x, y, z), h = y + (id === 70 || id === 72 ? 0.0625 : 0.02);
      solid.add([x, h, z, x, h, z + 1, x + 1, h, z + 1, x + 1, h, z], tile(id, meta, 0), sk, bl, 1);
      continue;
    }
    if (id === 65) {   // a ladder: against the block it hangs on
      const [sk, bl] = lightOf(x, y, z), t = tile(id, meta, 1), m = meta & 7, f = 0.06;
      const c = m === 2 ? [x, y, z + 1 - f, x, y + 1, z + 1 - f, x + 1, y + 1, z + 1 - f, x + 1, y, z + 1 - f]
        : m === 3 ? [x, y, z + f, x, y + 1, z + f, x + 1, y + 1, z + f, x + 1, y, z + f]
        : m === 4 ? [x + 1 - f, y, z, x + 1 - f, y + 1, z, x + 1 - f, y + 1, z + 1, x + 1 - f, y, z + 1]
        : [x + f, y, z, x + f, y + 1, z, x + f, y + 1, z + 1, x + f, y, z + 1];
      solid.add(c, t, sk, bl, 0.85);
      continue;
    }
    if (SMALL.has(id) && id !== 78) {   // flowers, torches, ...: two crossed pictures
      const [sk, bl] = lightOf(x, y, z), t = tile(id, meta, 1);
      solid.add([x + 0.15, y, z + 0.15, x + 0.15, y + 1, z + 0.15, x + 0.85, y + 1, z + 0.85, x + 0.85, y, z + 0.85], t, sk, bl, 0.9);
      solid.add([x + 0.15, y, z + 0.85, x + 0.15, y + 1, z + 0.85, x + 0.85, y + 1, z + 0.15, x + 0.85, y, z + 0.15], t, sk, bl, 0.9);
      continue;
    }
    if (x > 0 && z > 0 && y > 0 && x < sx - 1 && z < sz - 1 && y < sy - 1 && opaque3(id) && opaque3(ids[i - 1]) && opaque3(ids[i + 1]) &&
        opaque3(ids[i - sx]) && opaque3(ids[i + sx]) && opaque3(ids[i - sx * sz]) && opaque3(ids[i + sx * sz])) continue;   // buried: nothing shows
    let x0 = x, y0 = y, z0 = z, x1 = x + 1, y1 = y + 1, z1 = z + 1;
    if (id === 44) y1 = y + 0.5;
    else if (id === 78) y1 = y + 0.125;
    else if (id === 85) { x0 += 0.375; x1 -= 0.375; z0 += 0.375; z1 -= 0.375; }
    const full = y1 - y0 === 1 && x1 - x0 === 1;
    for (const [dx, dy, dz, shade, side, corners] of FACES) {
      const n = nb(x + dx, y + dy, z + dz);
      if (n !== -1 && full && (opaque3(n) || n === id && CLEAR[id])) continue;   // hidden behind its neighbour
      const [sk, bl] = opaque3(id) && full || n === -1 ? lightOf(x + dx, y + dy, z + dz) : lightOf(x, y, z);
      const v0 = dy === 0 ? 1 - (y1 - y0) : 0;
      solid.add(corners(x0, y0, z0, x1, y1, z1), tile(id, meta, side), id === 255 ? 6 : sk, bl, shade * (n === -1 ? 0.7 : 1), v0, 1);
    }
  }
  return { solid, wet };
}

function meshPlan() {   // planned blocks as see-through ghosts; ones to take away as red boxes
  const ghosts = new Quads(), red = [];
  for (const b of plan.values()) {
    if (b.id) {
      for (const [, , , shade, side, corners] of FACES) ghosts.add(corners(b.x, b.y, b.z, b.x + 1, b.y + 1, b.z + 1), tile(b.id, b.m || 0, side), 15, 0, shade);
    } else red.push(b);
  }
  return { ghosts, red };
}

// ---- picking: walk the ray from block to block (planned blocks count as there)
function pick3(o, d, max = 160) {
  if (!A) return null;
  let x = Math.floor(o[0]), y = Math.floor(o[1]), z = Math.floor(o[2]);
  const st = d.map(Math.sign), td = d.map(v => v === 0 ? Infinity : Math.abs(1 / v));
  const tm = [0, 1, 2].map(k => d[k] === 0 ? Infinity : ((d[k] > 0 ? Math.floor(o[k]) + 1 - o[k] : o[k] - Math.floor(o[k])) * td[k]));
  let n = [0, 0, 0];
  for (let t = 0; t < max;) {
    const i = areaIdx(x, y, z);
    if (i >= 0) {
      const p = plan.get(pkey(x, y, z)), id = A.ids[i];
      if (p && p.id) return { x, y, z, n, id: p.id, ghost: true };
      if (id !== 0 && id !== 254 && !WATER.has(id) && !LAVA.has(id)) return { x, y, z, n, id };
    }
    const k = tm[0] < tm[1] ? (tm[0] < tm[2] ? 0 : 2) : (tm[1] < tm[2] ? 1 : 2);
    t = tm[k]; tm[k] += td[k];
    if (k === 0) x += st[0]; else if (k === 1) y += st[1]; else z += st[2];
    n = [0, 0, 0]; n[k] = -st[k];
  }
  return null;
}
function rayAt(e) {
  const r = glCv.getBoundingClientRect();
  const nx = ((e.clientX - r.left) / r.width) * 2 - 1, ny = 1 - ((e.clientY - r.top) / r.height) * 2;
  const { f, r: rt, u } = camBasis(), th = Math.tan(FOV / 2), asp = r.width / r.height;
  const d = [0, 1, 2].map(k => f[k] + rt[k] * nx * th * asp + u[k] * ny * th);
  const l = Math.hypot(...d);
  return { o: [cam3.x, cam3.y, cam3.z], d: d.map(v => v / l) };
}
const openCell = (x, y, z) => {
  const i = areaIdx(x, y, z);
  if (i < 0 || y < 1 || y > 126) return false;
  const id = A.ids[i], p = plan.get(pkey(x, y, z));
  return (id === 0 || SMALL.has(id) || WATER.has(id)) && !(p && p.id);
};
// what a click at e would do: { x, y, z, erase / remove / place }, like the map's buildTarget
function target3(e, erase) {
  const { o, d } = rayAt(e), h = pick3(o, d);
  hit3 = h;
  if (!h) return null;
  if (erase) {
    if (h.ghost) return { x: h.x, y: h.y, z: h.z, erase: true };
    if (CLEAR[h.id] && !SMALL.has(h.id) || h.id === 254 || h.id === 7) return null;
    return { x: h.x, y: h.y, z: h.z, remove: true };
  }
  const t = { x: h.x + h.n[0], y: h.y + h.n[1], z: h.z + h.n[2] };
  if (!openCell(t.x, t.y, t.z)) return null;
  if (buildMode && buildTool === "fill") {
    t.cells = [{ x: t.x, y: t.y, z: t.z }];
    for (let y = t.y - 1; y >= 1 && t.cells.length < 32 && openCell(t.x, y, t.z); y--) t.cells.push({ x: t.x, y, z: t.z });
  }
  return t;
}
// boxCorner: while a box is dragged, the block under the pointer on the layer the box started on (the ray meets that
// layer's floor, or for taking away the top of the blocks there), so a drag is a flat rectangle; height comes after
function boxCorner(e, b) {
  const { o, d } = rayAt(e), py = b.erase ? b.a.y + 1 : b.a.y;
  if (Math.abs(d[1]) > 1e-4) {
    const t = (py - o[1]) / d[1];
    if (t > 0 && t < 160) return { x: Math.floor(o[0] + d[0] * t), y: b.a.y, z: Math.floor(o[2] + d[2] * t) };
  }
  const h = pick3(o, d);   // looking level with the layer: the block it points at, kept on the layer
  return h ? { x: h.x + (b.erase ? 0 : h.n[0]), y: b.a.y, z: h.z + (b.erase ? 0 : h.n[2]) } : null;
}
function boxCells(b) {
  const lo = { x: Math.min(b.a.x, b.b.x), y: Math.min(b.a.y, b.b.y), z: Math.min(b.a.z, b.b.z) };
  const hi = { x: Math.max(b.a.x, b.b.x), y: Math.max(b.a.y, b.b.y), z: Math.max(b.a.z, b.b.z) };
  if (b.up > 0) hi.y = Math.min(127, hi.y + b.up); else lo.y = Math.max(1, lo.y + (b.up || 0));   // taller, or deeper
  const cells = [];
  for (let y = lo.y; y <= hi.y; y++) for (let z = lo.z; z <= hi.z; z++) for (let x = lo.x; x <= hi.x; x++) {
    if (cells.length > 4096) return { lo, hi, cells };
    const side = x === lo.x || x === hi.x || z === lo.z || z === hi.z, cap = y === lo.y || y === hi.y;
    if (!b.erase && (boxShape === "hollow" && !side && !cap || boxShape === "walls" && !side)) continue;
    const i = areaIdx(x, y, z);
    if (i < 0) continue;
    const id = A.ids[i], p = plan.get(pkey(x, y, z));
    if (b.erase) {
      if (p && p.id) cells.push({ x, y, z, erase: true });
      else if ((!CLEAR[id] || SMALL.has(id)) && id !== 254 && id !== 7 && id !== 0) cells.push({ x, y, z, remove: true });
    } else if (openCell(x, y, z)) cells.push({ x, y, z });
  }
  return { lo, hi, cells };
}

// ---- the camera
function d3Follow() {   // behind and above the bot, looking at it
  const p = (S && (shown.get("me") || (S.out ? S : null))) || (A ? { x: A.x0 + A.sx / 2, y: A.y0 + 40, z: A.z0 + A.sz / 2 } : null);
  if (!p) return;
  const yaw = cam3.placed ? cam3.yaw : Math.PI / 4;
  cam3.x = p.x - Math.sin(yaw) * 9; cam3.z = p.z - Math.cos(yaw) * 9; cam3.y = p.y + 7;
  const dx = p.x - cam3.x, dy = p.y + 1 - cam3.y, dz = p.z - cam3.z;
  cam3.yaw = Math.atan2(dx, dz); cam3.pitch = Math.atan2(dy, Math.hypot(dx, dz));
  cam3.placed = true;
}
function moveCam(fw, rt, up) {
  const { f, r } = camBasis(), fl = Math.hypot(f[0], f[2]) || 1;
  cam3.x += f[0] / fl * fw + r[0] * rt; cam3.z += f[2] / fl * fw + r[2] * rt; cam3.y += up;
  cam3.y = Math.max(-5, Math.min(160, cam3.y));
  view.follow = false; $("followBtn").setAttribute("aria-pressed", "false");
}
function flyFree(dt) {
  if (!view.d3) return;
  const sp = (keys3.has("control") ? 24 : 10) * dt;
  const k = c => keys3.has(c) ? 1 : 0;
  const fw = k("w") - k("s"), rt = k("d") - k("a"), up = k(" ") + k("e") - k("q") - k("c");
  if (fw || rt || up) moveCam(fw * sp, rt * sp, up * sp);
}
document.addEventListener("keydown", e => {
  if (!view.d3 || e.target.closest("input, textarea, select")) return;
  const k = e.key.toLowerCase();
  if ("wasdqec ".includes(k) || k === "control") { keys3.add(k); if (k === " ") e.preventDefault(); }
  if (k === "f") d3Follow();
});
document.addEventListener("keyup", e => keys3.delete(e.key.toLowerCase()));
window.addEventListener("blur", () => keys3.clear());

// ---- pointer: drag to look, click to plan (or the block menu outside building), Shift + drag for a box
let down3 = null;
const fingers3 = new Map();
let pinch3 = null, long3 = null;
function look(dx, dy) {
  cam3.yaw -= dx * 0.005;
  cam3.pitch = Math.max(-1.55, Math.min(1.55, cam3.pitch - dy * 0.005));
}
// mobAt: the mob a ray from the pointer meets first, nearer than any block in the way (not while building: they
// aren't drawn then), as the box it's drawn as, a little bigger so it's easy to click
let mob3 = null;   // the one the pointer is on, outlined
function mobAt(e) {
  if (buildMode || !S || !S.out) return null;
  const { o, d } = rayAt(e), h = pick3(o, d);
  let best = null, bestT = h ? Math.hypot(h.x + 0.5 - o[0], h.y + 0.5 - o[1], h.z + 0.5 - o[2]) + 0.5 : 160;
  for (const m of S.entities || []) {
    if (m.kind !== "mob") continue;
    const p = shown.get(m.id) || m, lo = [p.x - 0.45, p.y - 0.05, p.z - 0.45], hi = [p.x + 0.45, p.y + 1.7, p.z + 0.45];
    let t0 = 0, t1 = bestT;
    for (let k = 0; k < 3 && t0 <= t1; k++) {
      if (Math.abs(d[k]) < 1e-9) { if (o[k] < lo[k] || o[k] > hi[k]) t0 = Infinity; continue; }
      let a = (lo[k] - o[k]) / d[k], b = (hi[k] - o[k]) / d[k];
      if (a > b) [a, b] = [b, a];
      t0 = Math.max(t0, a); t1 = Math.min(t1, b);
    }
    if (t0 <= t1 && t0 < bestT) { bestT = t0; best = m; }
  }
  return best;
}
function click3(e, erase) {
  if (buildMode) { applyTarget(target3(e, erase || buildTool === "erase")); return; }
  const t = target3(e, false), h = hit3;
  if (erase) { if (S && S.out) placeNow(supported(t)); return; }   // right-click: put down the block it holds
  const mob = mobAt(e);
  if (mob) { mobMenu(e, mob); return; }   // attack it, as on the map
  if (!h || h.ghost || !S || !S.out) { $("menu").hidden = true; return; }
  blockMenu(e, h.x, h.y, h.z, h.id, 16, heldBlock() ? supported(t) : null);
}
glCv.addEventListener("contextmenu", e => { e.preventDefault(); e.stopPropagation(); });
glCv.addEventListener("pointerdown", e => {
  e.stopPropagation();
  $("menu").hidden = true; selected = null;
  glCv.setPointerCapture(e.pointerId);
  if (e.pointerType === "touch") {
    fingers3.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (fingers3.size === 2) { clearTimeout(long3); down3 = null; box3 = null; pinch3 = twoF(); return; }
  }
  const erase = e.button === 2;
  // (a box waiting for its height: dragging still looks around, a click elsewhere drops it)
  down3 = { x: e.clientX, y: e.clientY, lx: e.clientX, ly: e.clientY, moved: false, erase, touch: e.pointerType === "touch", drop: !!(box3 && box3.pending) };
  if (down3.drop) return;
  if (buildMode && (e.shiftKey || rectMode)) {
    const er = erase || buildTool === "erase", t = target3(e, er);
    if (t) box3 = { a: t, b: t, erase: er, up: 0 };
    return;
  }
  if (down3.touch) long3 = setTimeout(() => { if (down3 && !down3.moved) { if (navigator.vibrate) navigator.vibrate(15); click3(e, true); down3 = null; } }, 500);
});
function twoF() { const [a, b] = [...fingers3.values()]; return { d: Math.hypot(a.x - b.x, a.y - b.y) || 1, x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }; }
glCv.addEventListener("pointermove", e => {
  e.stopPropagation();
  if (fingers3.has(e.pointerId)) fingers3.set(e.pointerId, { x: e.clientX, y: e.clientY });
  if (pinch3 && fingers3.size === 2) {   // two fingers: pinch flies forward / back, moving them slides the camera
    const n = twoF();
    moveCam(0, -(n.x - pinch3.x) * 0.03, (n.y - pinch3.y) * 0.03);   // two fingers moving: slide
    if (Math.abs(n.d / pinch3.d - 1) > 0.002) zoom3({ clientX: n.x, clientY: n.y }, (n.d / pinch3.d - 1) * 5);   // pinch: zoom where they are
    pinch3 = n; return;
  }
  if (box3 && !box3.pending) {
    const t = boxCorner(e, box3);
    if (t) box3.b = t;
    return;
  }
  if (down3) {
    const dx = e.clientX - down3.x, dy = e.clientY - down3.y;
    if (!down3.moved && Math.hypot(dx, dy) > 5) { down3.moved = true; clearTimeout(long3); }
    if (down3.moved) look(e.clientX - down3.lx, e.clientY - down3.ly);
    down3.lx = e.clientX; down3.ly = e.clientY;
    hover3 = null; return;
  }
  hover3 = buildMode ? target3(e, buildTool === "erase" || (e.buttons & 2) !== 0) : (target3(e, false), null);
  pointed = !buildMode && hit3 && !hit3.ghost && S && S.out ? hit3 : null;
  mob3 = mobAt(e);
  glCv.style.cursor = mob3 ? "pointer" : "";
});
function up3(e) {
  e.stopPropagation();
  fingers3.delete(e.pointerId); clearTimeout(long3);
  if (pinch3) { if (fingers3.size < 2) pinch3 = null; down3 = null; return; }
  if (box3 && !box3.pending) {   // it waits for its height (wheel, or the arrows) and Plan it
    box3.pending = true; showBox3();
    down3 = null; return;
  }
  if (down3 && !down3.moved && down3.drop) { box3 = null; showBox3(); }
  else if (down3 && !down3.moved && e.type === "pointerup") click3(e, down3.erase);
  down3 = null;
}
glCv.addEventListener("pointerup", up3);
glCv.addEventListener("pointercancel", up3);
glCv.addEventListener("pointerleave", () => { hover3 = null; pointed = null; mob3 = null; });
glCv.addEventListener("wheel", e => {
  e.preventDefault(); e.stopPropagation();
  if (box3) { boxHeight(e.deltaY < 0 ? 1 : -1); return; }   // taller / deeper
  zoom3(e, e.deltaY < 0 ? 1 : -1);
}, { passive: false });
// zoom3: towards what's under the pointer (or away), a part of the way there, so it slows down as it gets close
function zoom3(at, dir) {
  const { o, d } = rayAt(at), h = pick3(o, d);
  const dist = h ? Math.hypot(h.x + 0.5 - o[0], h.y + 0.5 - o[1], h.z + 0.5 - o[2]) : 20;
  let step = Math.max(0.5, Math.min(10, dist * 0.2)) * dir;
  if (dir > 0 && h && dist > 2) step = Math.min(step, dist - 1.5);   // not into the block (from right up against one, on through)
  if (step === 0) return;
  cam3.x += d[0] * step; cam3.y = Math.max(-5, Math.min(160, cam3.y + d[1] * step)); cam3.z += d[2] * step;
  view.follow = false; $("followBtn").setAttribute("aria-pressed", "false");
}
function zoomCentre(dir) { const r = glCv.getBoundingClientRect(); zoom3({ clientX: r.left + r.width / 2, clientY: r.top + r.height / 2 }, dir); }
function cycleShape() {
  boxShape = { solid: "hollow", hollow: "walls", walls: "solid" }[boxShape];
  $("toolShape").textContent = $("box3Shape").textContent = "Box: " + boxShape;
  showBox3();
}
$("toolShape").onclick = cycleShape;
$("box3Shape").onclick = cycleShape;
function boxHeight(d) { if (box3) { box3.up = Math.max(-64, Math.min(64, (box3.up || 0) + d)); showBox3(); } }
function applyBox3() {
  if (!box3) return;
  const { cells } = boxCells(box3);
  if (cells.length > 4096) { say("That box is too big: at most 4096 blocks", true); return; }
  box3 = null; showBox3();
  if (cells.length) applyRect(cells);
}
function showBox3() {   // the bar for a box waiting for its height
  const bar = $("box3Bar");
  bar.hidden = !(box3 && box3.pending && view.d3);
  if (bar.hidden) return;
  const { lo, hi, cells } = boxCells(box3);
  $("box3Info").textContent = `${hi.x - lo.x + 1} × ${hi.y - lo.y + 1} × ${hi.z - lo.z + 1}: ${cells.length > 4096 ? "too many" : cells.length} blocks ` +
    (box3.erase ? "to take away" : "to plan");
  $("box3Go").disabled = !cells.length || cells.length > 4096;
  $("box3Shape").hidden = box3.erase;
}
$("box3Up").onclick = () => boxHeight(1);
$("box3Down").onclick = () => boxHeight(-1);
$("box3Go").onclick = applyBox3;
$("box3Cancel").onclick = () => { box3 = null; showBox3(); };
document.addEventListener("keydown", e => {
  if (!view.d3 || !box3 || !box3.pending || e.target.closest("input, textarea, select")) return;
  if (e.key === "Enter") { e.preventDefault(); applyBox3(); }
  else if (e.key === "Escape") { box3 = null; showBox3(); }
  else if (e.key === "PageUp" || e.key === "ArrowUp") { e.preventDefault(); boxHeight(1); }
  else if (e.key === "PageDown" || e.key === "ArrowDown") { e.preventDefault(); boxHeight(-1); }
});

// ---- people: a blocky figure built from the skin the server boils down to 3 x 6 colours as seen from the front
// (hair, face, arm / shirt / arm twice, leg / legs / leg, leg / gap / leg), each colour a block of its part
const DEFAULT_SKIN = ["#3b2a1a", "#3b2a1a", "#3b2a1a", "#b98a6a", "#a87a5a", "#b98a6a", "#b98a6a", "#2aa5a5", "#b98a6a",
  "#a87a5a", "#2aa5a5", "#a87a5a", "#3a3a9a", "#3a3a9a", "#3a3a9a", "#3a3a9a", "", "#3a3a9a"];
const facing3 = new Map();   // which way each one last walked (bots say which way they face; others don't)
function hexRGB(h) { return [parseInt(h.slice(1, 3), 16) / 255, parseInt(h.slice(3, 5), 16) / 255, parseInt(h.slice(5, 7), 16) / 255]; }
function figure(out, p, f, skin, hat, light) {
  const R = [f[1], -f[0]];   // the figure's left-to-right as you face it is its own right-to-left
  for (let r = 0; r < 6; r++) for (let c = 0; c < 3; c++) {
    const hex = hat && r === 0 ? "#f2c94c" : skin[r * 3 + c];
    if (!hex) continue;
    const col = hexRGB(hex), lx = (1 - c) * 0.2, y1 = 1.8 - r * 0.3, y0 = y1 - 0.3;
    const d = r < 2 ? 0.25 : r < 4 && c === 1 ? 0.15 : 0.125;   // head, body, arms and legs
    FACES.forEach(([dx, dy, dz, shade, , corners]) => {
      const k = (dy ? (dy > 0 ? 1 : 0.55) : dx ? 0.72 : 0.88) * light, q = corners(lx - 0.1, y0, -d, lx + 0.1, y1, d);
      for (const i of [0, 1, 2, 0, 2, 3]) {
        const x = q[i * 3], y = q[i * 3 + 1], z = q[i * 3 + 2];
        out.push(p.x + x * R[0] + z * f[0], p.y + y, p.z + x * R[1] + z * f[1], col[0] * k, col[1] * k, col[2] * k);
      }
    });
  }
}
function faceOf(id, p, yaw) {
  if (yaw !== undefined) return [-Math.sin(yaw * Math.PI / 180), Math.cos(yaw * Math.PI / 180)];
  const o = facing3.get(id);
  if (!o) { facing3.set(id, { x: p.x, z: p.z, f: [0, 1] }); return [0, 1]; }
  const dx = p.x - o.x, dz = p.z - o.z, l = Math.hypot(dx, dz);
  if (l > 0.05) { o.f = [dx / l, dz / l]; o.x = p.x; o.z = p.z; }
  return o.f;
}
function drawCol(data, mvp, off) {
  if (!data.length) return;
  const gl = V3.gl, P = V3.col;
  gl.useProgram(P.p);
  gl.uniformMatrix4fv(P.u.uMVP, false, mvp); gl.uniform3fv(P.u.uOff, off);
  if (!V3.colBuf) V3.colBuf = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, V3.colBuf);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(data), gl.STREAM_DRAW);
  gl.enableVertexAttribArray(P.aPos); gl.vertexAttribPointer(P.aPos, 3, gl.FLOAT, false, 24, 0);
  gl.enableVertexAttribArray(P.aL); gl.vertexAttribPointer(P.aL, 3, gl.FLOAT, false, 24, 12);
  gl.drawArrays(gl.TRIANGLES, 0, data.length / 6);
  gl.disableVertexAttribArray(P.aL);
}

// mobColour: hostile ones red; the others green, and yellow once they've been in a fight (attacked: they don't
// start one), for as long as the page is open
const HOSTILE3 = new Set(["creeper", "skeleton", "spider", "zombie", "slime", "ghast", "giant", "mob"]);
const attacked3 = new Set();
function mobColour(e) {
  if (HOSTILE3.has((e.name || "").toLowerCase())) return [0.78, 0.22, 0.18, 1];
  return attacked3.has(e.id) ? [0.92, 0.78, 0.15, 1] : [0.3, 0.72, 0.36, 1];
}

// ---- drawing
function boxLines(x0, y0, z0, x1, y1, z1) {
  const c = [[x0, y0, z0], [x1, y0, z0], [x1, y0, z1], [x0, y0, z1], [x0, y1, z0], [x1, y1, z0], [x1, y1, z1], [x0, y1, z1]], out = [];
  for (const [a, b] of [[0, 1], [1, 2], [2, 3], [3, 0], [4, 5], [5, 6], [6, 7], [7, 4], [0, 4], [1, 5], [2, 6], [3, 7]]) out.push(...c[a], ...c[b]);
  return out;
}
function boxTris(x0, y0, z0, x1, y1, z1) {
  const out = [];
  for (const [, , , , , corners] of FACES) { const c = corners(x0, y0, z0, x1, y1, z1); for (const i of [0, 1, 2, 0, 2, 3]) out.push(c[i * 3], c[i * 3 + 1], c[i * 3 + 2]); }
  return out;
}
function drawFlat(data, mode, color, mvp, off) {
  if (!data.length) return;
  const gl = V3.gl, P = V3.flat;
  gl.useProgram(P.p);
  gl.uniformMatrix4fv(P.u.uMVP, false, mvp); gl.uniform3fv(P.u.uOff, off); gl.uniform4fv(P.u.uColor, color);
  if (!V3.flatBuf) V3.flatBuf = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, V3.flatBuf);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(data), gl.STREAM_DRAW);
  gl.bindVertexArray(null);
  gl.enableVertexAttribArray(P.aPos);
  gl.vertexAttribPointer(P.aPos, 3, gl.FLOAT, false, 12, 0);
  gl.drawArrays(mode, 0, data.length / 3);
}
function drawMesh(m, mvp, off, alpha, L, eye) {
  if (!m || !m.count) return;
  const gl = V3.gl, P = V3.prog;
  gl.useProgram(P.p);
  gl.uniformMatrix4fv(P.u.uMVP, false, mvp); gl.uniform3fv(P.u.uOff, off); gl.uniform1f(P.u.uAlpha, alpha);
  gl.uniform1f(P.u.uSub, L.subtract); gl.uniform3fv(P.u.uTint, L.tint); gl.uniform3fv(P.u.uFog, L.bg.map(c => c / 255));
  gl.uniform3fv(P.u.uEye, eye); gl.uniform1f(P.u.uFar, 110);
  gl.activeTexture(gl.TEXTURE0); gl.bindTexture(gl.TEXTURE_2D, V3.tex); gl.uniform1i(P.u.uTex, 0);
  gl.bindBuffer(gl.ARRAY_BUFFER, m.vb); gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, m.ib);
  gl.enableVertexAttribArray(P.aPos); gl.vertexAttribPointer(P.aPos, 3, gl.FLOAT, false, 32, 0);
  gl.enableVertexAttribArray(P.aUV); gl.vertexAttribPointer(P.aUV, 2, gl.FLOAT, false, 32, 12);
  gl.enableVertexAttribArray(P.aL); gl.vertexAttribPointer(P.aL, 3, gl.FLOAT, false, 32, 20);
  gl.drawElements(gl.TRIANGLES, m.count, gl.UNSIGNED_INT, 0);
  gl.disableVertexAttribArray(P.aUV); gl.disableVertexAttribArray(P.aL);
}

// hpBars3: a health bar over each mob the bot is fighting (or that is after it), facing the camera
function hpBars3(mvp, zero) {
  const c = S.combat;
  if (!c || !c.enemies || !c.enemies.length) return;
  const { r, u } = camBasis(), back = [], fill = [], aim = [];
  const quad = (out, p, x0, x1, y0, y1) => {
    const at = (x, y) => [p.x + r[0] * x + u[0] * y, p.y + 2 + r[1] * x + u[1] * y, p.z + r[2] * x + u[2] * y];
    for (const [x, y] of [[x0, y0], [x1, y0], [x1, y1], [x0, y0], [x1, y1], [x0, y1]]) out.push(...at(x, y));
  };
  for (const en of c.enemies) {
    const m = (S.entities || []).find(e => e.id === en.id);
    if (!m) continue;
    const p = shown.get(m.id) || m, k = Math.max(0, Math.min(1, en.hp / en.max));
    quad(en.turn ? aim : back, p, -0.52, 0.52, -0.09, 0.09);
    quad(back, p, -0.46, 0.46, -0.05, 0.05);
    if (k > 0) quad(fill, p, -0.46, -0.46 + 0.92 * k, -0.05, 0.05);
  }
  V3.gl.disable(V3.gl.DEPTH_TEST);   // seen through walls: it's what the fight is about
  drawFlat(aim, V3.gl.TRIANGLES, [0.95, 0.8, 0.25, 1], mvp, zero);
  drawFlat(back, V3.gl.TRIANGLES, [0.12, 0.05, 0.05, 1], mvp, zero);
  drawFlat(fill, V3.gl.TRIANGLES, [0.88, 0.2, 0.2, 1], mvp, zero);
  V3.gl.enable(V3.gl.DEPTH_TEST);
}
function draw3d(dt) {
  if (!V3) {
    try { V3 = initGL(); } catch (e) { V3 = null; console.error(e); }
    if (!V3) { say("This browser can't show the 3D view (no WebGL 2)", true); setView("iso"); return; }
  }
  if (!A || !S) return;
  const gl = V3.gl;
  if (!cam3.placed || view.follow && !cam3.followed) { d3Follow(); cam3.followed = true; }
  if (!view.follow) cam3.followed = false;
  flyFree(dt);
  // the area loads around where the camera looks (the map's camera point)
  const { f } = camBasis();
  cam = { x: cam3.x + f[0] * 12, y: cam3.y, z: cam3.z + f[2] * 12 };

  if (V3.area !== A) {   // the area changed: build its mesh again
    const { solid, wet } = meshArea(A);
    V3.solid = solid.upload(gl, V3.solid); V3.wet = wet.upload(gl, V3.wet);
    V3.area = A; V3.areaOff = [A.x0, A.y0, A.z0];
  }
  if (V3.plan !== plan || V3.planSize !== plan.size || terrainDirty) {
    const { ghosts, red } = meshPlan();
    V3.ghosts = ghosts.upload(gl, V3.ghosts); V3.red = red;
    V3.plan = plan; V3.planSize = plan.size; terrainDirty = false;
  }

  const dpr = Math.min(2, window.devicePixelRatio || 1), w = Math.round(glCv.clientWidth * dpr), h = Math.round(glCv.clientHeight * dpr);
  if (glCv.width !== w || glCv.height !== h) { glCv.width = w; glCv.height = h; }
  gl.viewport(0, 0, w, h);
  const L = sky(worldTime(), A.dim);
  gl.clearColor(L.bg[0] / 255, L.bg[1] / 255, L.bg[2] / 255, 1);
  gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
  gl.enable(gl.DEPTH_TEST); gl.disable(gl.CULL_FACE);
  // everything is drawn relative to the block the camera is in (small numbers keep it steady far from 0, 0)
  const org = [Math.floor(cam3.x), Math.floor(cam3.y), Math.floor(cam3.z)];
  const eye = [cam3.x - org[0], cam3.y - org[1], cam3.z - org[2]];
  const mvp = mul4(perspective(FOV, w / Math.max(1, h), 0.05, 400), viewMatrix(eye));
  const rel = p => [p[0] - org[0], p[1] - org[1], p[2] - org[2]];
  const areaOff = rel(V3.areaOff), zero = rel([0, 0, 0]);

  gl.disable(gl.BLEND); gl.depthMask(true);
  drawMesh(V3.solid, mvp, areaOff, 1, L, eye);
  // the bot and the others: plain boxes (a body and a head)
  // the bot and the others in their skins' colours; mobs are red boxes, and out of sight while you build
  // (a fight is turn by turn, so it waits for you to look)
  const figs = [], lightNow = 1 - 0.6 * L.dark;
  for (const en of (S.combat && S.combat.enemies) || []) attacked3.add(en.id);
  if (S.task && S.task.kind === "fight" && S.task.slot) attacked3.add(S.task.slot);
  const mobEdges = [];   // a dark outline, so a green one stands out on grass
  if (S.out) {
    const me = shown.get("me") || S;
    figure(figs, me, faceOf("me", me, S.yaw), S.skin && S.skin.length >= 18 ? S.skin : DEFAULT_SKIN, true, lightNow);
  }
  for (const e of S.entities || []) {
    const p = shown.get(e.id) || e;
    if (e.kind === "item") drawFlat(boxTris(p.x - 0.12, p.y, p.z - 0.12, p.x + 0.12, p.y + 0.24, p.z + 0.12), gl.TRIANGLES, [0.95, 0.8, 0.3, 1], mvp, zero);
    else if (e.kind === "mob") { if (!buildMode) drawFlat(boxTris(p.x - 0.35, p.y, p.z - 0.35, p.x + 0.35, p.y + 1.6, p.z + 0.35), gl.TRIANGLES, mobColour(e), mvp, zero); mobEdges.push(...boxLines(p.x - 0.35, p.y, p.z - 0.35, p.x + 0.35, p.y + 1.6, p.z + 0.35)); }
    else figure(figs, p, faceOf(e.id, p), e.skin && e.skin.length >= 18 ? e.skin : DEFAULT_SKIN, e.kind === "bot", lightNow);
  }
  drawCol(figs, mvp, zero);
  drawFlat(mobEdges, gl.LINES, [0.08, 0.08, 0.08, 1], mvp, zero);
  if (!buildMode) hpBars3(mvp, zero);

  gl.enable(gl.BLEND); gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
  gl.depthMask(false);
  drawMesh(V3.wet, mvp, areaOff, 0.7, L, eye);
  drawMesh(V3.ghosts, mvp, zero, 0.5, { subtract: 0, tint: [1, 1, 1], bg: L.bg }, eye);
  const redTris = [], redLines = [];
  for (const b of V3.red) { redTris.push(...boxTris(b.x - 0.01, b.y - 0.01, b.z - 0.01, b.x + 1.01, b.y + 1.01, b.z + 1.01)); redLines.push(...boxLines(b.x - 0.01, b.y - 0.01, b.z - 0.01, b.x + 1.01, b.y + 1.01, b.z + 1.01)); }
  drawFlat(redTris, gl.TRIANGLES, [1, 0.15, 0.1, 0.3], mvp, zero);
  gl.depthMask(true);
  drawFlat(redLines, gl.LINES, [1, 0.3, 0.2, 0.9], mvp, zero);

  // what the pointer is at, and the box being dragged
  gl.disable(gl.DEPTH_TEST);
  if (box3) {
    const { lo, hi, cells } = boxCells(box3), col = box3.erase ? [1, 0.3, 0.2, 1] : [1, 1, 1, 1];
    drawFlat(boxLines(lo.x, lo.y, lo.z, hi.x + 1, hi.y + 1, hi.z + 1), gl.LINES, col, mvp, zero);
    gl.enable(gl.DEPTH_TEST);
    const t = [];
    for (const c of cells.slice(0, 4096)) t.push(...boxTris(c.x + 0.05, c.y + 0.05, c.z + 0.05, c.x + 0.95, c.y + 0.95, c.z + 0.95));
    drawFlat(t, gl.TRIANGLES, box3.erase ? [1, 0.2, 0.1, 0.22] : [1, 1, 1, 0.16], mvp, zero);
    gl.disable(gl.DEPTH_TEST);
    $("coords").textContent = `${hi.x - lo.x + 1} × ${hi.y - lo.y + 1} × ${hi.z - lo.z + 1}`;
  } else if (hover3) {
    for (const c of hover3.cells || [hover3]) {
      const col = hover3.erase || hover3.remove ? [1, 0.3, 0.2, 1] : [1, 1, 1, 1];
      drawFlat(boxLines(c.x - 0.005, c.y - 0.005, c.z - 0.005, c.x + 1.005, c.y + 1.005, c.z + 1.005), gl.LINES, col, mvp, zero);
    }
    $("coords").textContent = `${hover3.x} ${hover3.y} ${hover3.z}`;
  } else if (mob3 && !buildMode) {
    const p = shown.get(mob3.id) || mob3;
    drawFlat(boxLines(p.x - 0.37, p.y - 0.01, p.z - 0.37, p.x + 0.37, p.y + 1.62, p.z + 0.37), gl.LINES, [1, 1, 1, 1], mvp, zero);
  } else if (hit3 && !buildMode) {
    const c = hit3;
    drawFlat(boxLines(c.x - 0.005, c.y - 0.005, c.z - 0.005, c.x + 1.005, c.y + 1.005, c.z + 1.005), gl.LINES, [0, 0, 0, 0.8], mvp, zero);
  }
  if (selected) drawFlat(boxLines(selected.x - 0.01, selected.y - 0.01, selected.z - 0.01, selected.x + 1.01, selected.y + 1.01, selected.z + 1.01), gl.LINES, [1, 1, 0.3, 1], mvp, zero);
  gl.enable(gl.DEPTH_TEST);

  const bub = $("bubble");
  if (S.out && S.status) { bub.hidden = false; if (bub.textContent !== S.status) bub.textContent = S.status; } else bub.hidden = true;
  tagsEl.innerHTML = "";
}
