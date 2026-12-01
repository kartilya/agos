// The page works without this file. It adds the moving water, its pause button, and the copy button.

const hero = document.querySelector('.hero')
const holder = hero.querySelector('.current')
const canvas = hero.querySelector('.current-live')
const button = hero.querySelector('.motion')
const label = button.querySelector('.sr')
const calm = matchMedia('(prefers-reduced-motion: reduce)')

let water = null
let raf = 0
let clock = 0 // seconds of water time; it stops while paused
let last = 0
let paused = calm.matches // someone who asked for less motion starts with still water
let rendered = true // false while the browser is skipping the hero
let onScreen = true

const moving = () => !paused && rendered && onScreen && !document.hidden

function tick(now) {
  raf = 0
  if (!water || !moving()) return
  clock += Math.min((now - last) / 1000, 0.05)
  last = now
  water.frame(clock)
  raf = requestAnimationFrame(tick)
}
function sync() {
  if (moving() && !raf) {
    last = performance.now()
    raf = requestAnimationFrame(tick)
  }
}
function showPaused() {
  button.toggleAttribute('data-paused', paused)
  label.textContent = paused ? 'Play the animation' : 'Pause the animation'
}

button.addEventListener('click', () => {
  paused = !paused
  showPaused()
  sync()
})
calm.addEventListener('change', () => {
  paused = calm.matches
  showPaused()
  sync()
})
document.addEventListener('visibilitychange', sync)

// Stop drawing when the browser stops rendering the hero (content-visibility: auto on .current),
// and, where that event doesn't exist, when the hero has scrolled away.
holder.addEventListener('contentvisibilityautostatechange', (e) => {
  rendered = !e.skipped
  sync()
})
new IntersectionObserver(
  ([entry]) => {
    onScreen = entry.isIntersecting
    sync()
  },
  { rootMargin: '120px' },
).observe(hero)

hero.addEventListener('pointermove', (e) => {
  if (!water || e.pointerType === 'touch') return
  const box = canvas.getBoundingClientRect()
  water.touch((e.clientX - box.left) / box.width, (e.clientY - box.top) / box.height, true)
})
hero.addEventListener('pointerleave', () => water?.touch(0.5, 0.5, false))

async function start() {
  try {
    const { createCurrent } = await import('./current.js')
    water = createCurrent(canvas)
  } catch {
    return // no WebGL: the drawn waves stay
  }
  new ResizeObserver(() => {
    water.resize()
    if (!raf) water.frame(clock)
  }).observe(canvas)
  clock = 40 // start mid-flow, not from flat water
  water.frame(clock)
  hero.dataset.water = 'live'
  button.hidden = false
  showPaused()
  sync()
}
// The words paint first; the water's code is fetched once the browser is idle.
if ('requestIdleCallback' in window) requestIdleCallback(start, { timeout: 1500 })
else setTimeout(start, 200)

// Copy buttons beside commands.
const said = document.getElementById('said')
for (const copy of document.querySelectorAll('.copy')) {
  copy.addEventListener('click', async () => {
    const source = document.getElementById(copy.dataset.copy)
    try {
      await navigator.clipboard.writeText(source.textContent)
      copy.textContent = 'Copied'
      said.textContent = 'Command copied'
    } catch {
      // No clipboard access: select the command so one keypress copies it.
      getSelection().selectAllChildren(source)
      said.textContent = 'Command selected. Press copy.'
    }
    setTimeout(() => {
      copy.textContent = 'Copy'
      said.textContent = ''
    }, 2000)
  })
}
