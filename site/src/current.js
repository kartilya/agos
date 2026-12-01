// The hero's water: the logo's wave lines, a few dozen of them, drawn as ribbons on a
// plane that runs away from the viewer, each carrying brighter dashes downstream.
// Everything moves in the vertex shader, so a frame costs one draw call.
import {
  BufferAttribute,
  BufferGeometry,
  DoubleSide,
  Mesh,
  PerspectiveCamera,
  Scene,
  ShaderMaterial,
  Vector2,
  WebGLRenderer,
} from 'three'

const vertex = /* glsl */ `
  attribute float aU;     // 0..1 along the line, upstream to downstream
  attribute float aRow;   // 0 nearest the viewer .. 1 at the horizon
  attribute float aSide;  // -1 / +1: the two edges of the ribbon
  attribute float aSeed;

  uniform float uTime;
  uniform vec2 uRes;      // drawing buffer size in px
  uniform float uPx;      // device pixels per CSS pixel
  uniform vec3 uTouch;    // where the pointer meets the water (x, z) and how hard

  varying float vSide;
  varying float vU;
  varying float vRow;
  varying float vSeed;
  varying float vWidth;

  const float WIDTH = 30.0;
  const float NEAR = 5.0;
  const float FAR = -24.0;

  vec3 place(float u) {
    float x = (u - 0.5) * WIDTH;
    float z = mix(NEAR, FAR, aRow);
    // The whole bundle snakes like a river, and each line wanders a little by itself.
    z += 1.1 * sin(x * 0.21 - uTime * 0.22 + z * 0.11);
    z += 0.32 * sin(x * 0.63 - uTime * 0.48 + aSeed * 6.283);
    // The swell travels downstream (+x): three sizes of wave.
    float y = 0.34 * sin(x * 0.19 - uTime * 0.38 + z * 0.16);
    y += 0.2 * sin(x * 0.56 - uTime * 0.85 + z * 0.37);
    y += 0.09 * sin(x * 1.37 - uTime * 1.5 + z * 0.9 + aSeed * 6.283);
    // The water lifts under the pointer.
    vec2 d = vec2(x - uTouch.x, (z - uTouch.y) * 0.6);
    y += uTouch.z * 0.7 * exp(-dot(d, d) * 0.09);
    return vec3(x, y, z);
  }

  void main() {
    vec4 here = projectionMatrix * modelViewMatrix * vec4(place(aU), 1.0);
    vec4 next = projectionMatrix * modelViewMatrix * vec4(place(aU + 0.004), 1.0);
    vec2 a = here.xy / here.w * uRes;
    vec2 b = next.xy / next.w * uRes;
    vec2 along = normalize(b - a + vec2(1e-5, 0.0));
    vec2 across = vec2(-along.y, along.x);
    // Near lines are thicker. One extra pixel each side is the soft edge.
    float width = mix(2.7, 0.9, pow(aRow, 0.6)) * uPx;
    vWidth = width;
    here.xy += across * (width * 0.5 + uPx) * aSide / uRes * 2.0 * here.w;
    gl_Position = here;
    vSide = aSide;
    vU = aU;
    vRow = aRow;
    vSeed = aSeed;
  }
`

const fragment = /* glsl */ `
  precision highp float;
  uniform float uTime;
  uniform float uPx;
  varying float vSide;
  varying float vU;
  varying float vRow;
  varying float vSeed;
  varying float vWidth;

  void main() {
    // Soft edge: vSide runs -1..1 across the ribbon, padding included.
    float half_ = vWidth * 0.5 + uPx;
    float edge = 1.0 - smoothstep(vWidth * 0.5 - 0.5 * uPx, half_, abs(vSide) * half_);
    // Dashes of brighter water, each line at its own pace, always downstream.
    float pace = 0.05 + 0.05 * vSeed;
    float dash = fract(vU * (5.0 + 4.0 * vSeed) - uTime * pace * 2.2 + vSeed * 17.0);
    float bright = smoothstep(0.0, 0.1, dash) * (1.0 - smoothstep(0.34, 0.86, dash));
    // The far water fades into the sky; the nearest lines soften so they don't crowd the foot of the page.
    float depth = (1.0 - smoothstep(0.42, 1.0, vRow)) * smoothstep(0.0, 0.12, vRow);
    float alpha = edge * depth * mix(0.2, 0.92, bright);
    gl_FragColor = vec4(1.0, 1.0, 1.0, alpha);
  }
`

function ribbons(rows, segments) {
  const perRow = (segments + 1) * 2
  const u = new Float32Array(rows * perRow)
  const row = new Float32Array(rows * perRow)
  const side = new Float32Array(rows * perRow)
  const seed = new Float32Array(rows * perRow)
  const index = new Uint32Array(rows * segments * 6)
  let v = 0
  let i = 0
  for (let r = 0; r < rows; r++) {
    // Rows bunch toward the viewer, so the foreground isn't sparse once perspective has spread it.
    const depth = Math.pow(r / (rows - 1), 1.35)
    const s = (Math.sin(r * 127.1) * 43758.5453) % 1
    const rowSeed = Math.abs(s)
    for (let k = 0; k <= segments; k++) {
      for (const edge of [-1, 1]) {
        u[v] = k / segments
        row[v] = depth
        side[v] = edge
        seed[v] = rowSeed
        v++
      }
      if (k < segments) {
        const a = r * perRow + k * 2
        index.set([a, a + 1, a + 2, a + 1, a + 3, a + 2], i)
        i += 6
      }
    }
  }
  const g = new BufferGeometry()
  // The shader places every vertex; this attribute only tells three how many there are.
  g.setAttribute('position', new BufferAttribute(new Float32Array(rows * perRow * 3), 3))
  g.setAttribute('aU', new BufferAttribute(u, 1))
  g.setAttribute('aRow', new BufferAttribute(row, 1))
  g.setAttribute('aSide', new BufferAttribute(side, 1))
  g.setAttribute('aSeed', new BufferAttribute(seed, 1))
  g.setIndex(new BufferAttribute(index, 1))
  return g
}

/**
 * Draws the water on `canvas`. Returns { frame(seconds), resize(), touch(x, y, on), dispose() };
 * the caller owns the clock, so it decides when the water moves. Throws where WebGL is missing.
 */
export function createCurrent(canvas) {
  const renderer = new WebGLRenderer({ canvas, alpha: true, antialias: false, powerPreference: 'low-power' })
  renderer.setClearColor(0x000000, 0)
  const scene = new Scene()
  const camera = new PerspectiveCamera(36, 1, 0.1, 80)
  const small = Math.min(window.innerWidth, window.innerHeight) < 600
  const uniforms = {
    uTime: { value: 0 },
    uRes: { value: new Vector2(1, 1) },
    uPx: { value: 1 },
    uTouch: { value: { x: 0, y: 0, z: 0 } },
  }
  const material = new ShaderMaterial({
    vertexShader: vertex,
    fragmentShader: fragment,
    uniforms,
    transparent: true,
    depthTest: false,
    depthWrite: false,
    // A ribbon is built in screen space, so which way it faces is an accident of its slope.
    side: DoubleSide,
  })
  const geometry = ribbons(small ? 34 : 52, small ? 110 : 180)
  const mesh = new Mesh(geometry, material)
  mesh.frustumCulled = false
  scene.add(mesh)

  const touch = { x: 0, z: 0, want: 0, have: 0 }

  function resize() {
    const w = canvas.clientWidth
    const h = canvas.clientHeight
    if (!w || !h) return
    const px = Math.min(window.devicePixelRatio || 1, 2)
    renderer.setPixelRatio(px)
    renderer.setSize(w, h, false)
    uniforms.uRes.value.set(w * px, h * px)
    uniforms.uPx.value = px
    camera.aspect = w / h
    // A tall phone screen looks down the river from higher up, so the water still fills its lower half.
    const tall = Math.min(Math.max(h / w, 0.5), 2.2)
    const y = 2.1 + tall * 1.5
    const z = 8.5 + tall * 1.2
    camera.position.set(0, y, z)
    // Looking only slightly down puts the far water about halfway up the hero, below the headline.
    camera.lookAt(0, y - (0.125 - 0.018 * tall) * (z + 3), -3)
    camera.updateProjectionMatrix()
  }

  function frame(seconds) {
    touch.have += (touch.want - touch.have) * 0.06
    uniforms.uTime.value = seconds
    uniforms.uTouch.value = { x: touch.x, y: touch.z, z: touch.have }
    renderer.render(scene, camera)
  }

  resize()
  return {
    frame,
    resize,
    /** x, y: the pointer, 0..1 across and down the canvas. */
    touch(x, y, on) {
      touch.x = (x - 0.5) * 22
      touch.z = 4 - y * 14
      touch.want = on ? 1 : 0
    },
    dispose() {
      geometry.dispose()
      material.dispose()
      renderer.dispose()
    },
  }
}
