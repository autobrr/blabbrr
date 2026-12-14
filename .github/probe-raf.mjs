import { execFileSync, spawn } from "node:child_process"
import { existsSync } from "node:fs"

const [modulePath, statePath, roundsArg, everyArg, remedyArg] = process.argv.slice(2)
const { chromium } = await import(modulePath)
const rounds = Number(roundsArg ?? 40)
const every = Number(everyArg ?? 12000)
const remedyAt = Number(remedyArg ?? -1)
const executablePath = [process.env.BLABBRR_CHROMIUM, chromium.executablePath(), "/usr/bin/chromium"].find((candidate) => candidate && existsSync(candidate))

const html = `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1">
<style>
html,body{margin:0;height:100%;overflow:hidden;background:#15171c;color:#d7dae0;font:14px/20px system-ui}
.panes{position:relative;width:100vw;height:100vh;overflow:hidden;touch-action:pan-y}
.track{display:flex;width:300vw;height:100%;transform:translate3d(-100vw,0,0)}
.pane{width:100vw;height:100%;overflow:hidden}
.row{padding:2px 12px;border-bottom:1px solid #23262d}
.scrim{position:absolute;inset:0;background:#000;opacity:0;pointer-events:none}
</style>
<div class="panes"><div class="track" id="track"></div><div class="scrim" id="scrim"></div></div>
<script>
const track = document.getElementById("track")
const scrim = document.getElementById("scrim")
for (let pane = 0; pane < 3; pane++) {
  const box = document.createElement("div")
  box.className = "pane"
  for (let line = 0; line < 60; line++) {
    const row = document.createElement("div")
    row.className = "row"
    row.textContent = "Line " + line + " of pane " + pane + " with enough words to wrap across the phone width and fill the row"
    box.append(row)
  }
  track.append(box)
}
let pending = null
let startX = 0
const place = (dx) => {
  track.style.transform = "translate3d(calc(-100vw + " + dx + "px),0,0)"
  scrim.style.opacity = String(Math.min(0.5, Math.abs(dx) / 600))
}
const flush = () => {
  if (pending === null) return
  const dx = pending
  pending = null
  place(dx)
}
track.addEventListener("touchstart", (event) => { startX = event.touches[0].clientX }, { passive: true })
track.addEventListener("touchmove", (event) => {
  const first = pending === null
  pending = event.touches[0].clientX - startX
  if (first) requestAnimationFrame(flush)
}, { passive: true })
window.record = (ms, animate) => new Promise((resolve) => {
  const stamps = []
  const begin = performance.now()
  const tick = (now) => {
    stamps.push(now)
    if (animate) place(Math.round(Math.sin((now - begin) / 300) * 250))
    if (performance.now() - begin < ms) {
      requestAnimationFrame(tick)
      return
    }
    const gaps = stamps.slice(1).map((stamp, index) => Math.round(stamp - stamps[index]))
    resolve({ frames: gaps.length, max: Math.max(0, ...gaps), late: gaps.filter((gap) => gap > 34).length, slow: gaps.filter((gap) => gap >= 100).length, visible: document.visibilityState, focus: document.hasFocus() })
  }
  requestAnimationFrame(tick)
})
</script>`

const open = async () => {
  const browser = await chromium.launch({ executablePath })
  const context = await browser.newContext({ viewport: { width: 390, height: 844 }, colorScheme: "dark", hasTouch: true, isMobile: true, deviceScaleFactor: 3 })
  const page = await context.newPage()
  await page.setContent(html)
  const cdp = await context.newCDPSession(page)
  return { browser, page, cdp }
}

const measure = async ({ page, cdp }) => {
  const still = await page.evaluate(() => window.record(1000, false))
  const moving = await page.evaluate(() => window.record(1500, true))
  const touch = (type, x, y) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y }] })
  const recording = page.evaluate(() => window.record(1200, false))
  const started = Date.now()
  const steps = []
  await touch("touchStart", 40, 422)
  for (let step = 1; step <= 14; step++) {
    const before = Date.now()
    await touch("touchMove", 40 + (250 * step) / 14, 422)
    await page.waitForTimeout(16)
    steps.push(Date.now() - before)
  }
  await touch("touchEnd")
  const dragMs = Date.now() - started
  const drag = await recording
  await page.evaluate(() => place(0))
  return { still, moving, drag: { ...drag, ms: dragMs, step: Math.max(...steps) } }
}

const brief = (sample) => `${sample.frames}f max${sample.max} late${sample.late} slow${sample.slow}`
const state = (label) => {
  try {
    process.stdout.write(execFileSync("bash", [statePath, label], { encoding: "utf8", timeout: 30000 }))
  } catch (error) {
    console.log("PROBE-STATE " + label + " failed " + String(error.message).slice(0, 120))
  }
}

const kept = await open()
const first = Date.now()
for (let round = 0; round < rounds; round++) {
  const began = Date.now()
  if (round === remedyAt) {
    const held = spawn("caffeinate", ["-dimsu", "-t", "1800"], { detached: true, stdio: "ignore" })
    held.on("error", (error) => console.log("PROBE-RAF remedy failed " + error.message))
    held.unref()
    console.log(`PROBE-RAF round=${round} remedy started`)
  }
  state("round" + round)
  for (const kind of ["kept", "fresh"]) {
    try {
      const target = kind === "kept" ? kept : await open()
      const result = await measure(target)
      if (kind === "fresh") await target.browser.close()
      console.log(`PROBE-RAF round=${round} at=${Math.round((began - first) / 1000)}s ${kind} still[${brief(result.still)}] moving[${brief(result.moving)}] drag[${brief(result.drag)} ms${result.drag.ms} step${result.drag.step}] visible=${result.moving.visible} focus=${result.moving.focus}`)
    } catch (error) {
      console.log(`PROBE-RAF round=${round} ${kind} failed ${String(error.message).slice(0, 200)}`)
    }
  }
  const rest = every - (Date.now() - began)
  if (rest > 0) await new Promise((resolve) => setTimeout(resolve, rest))
}
await kept.browser.close()
console.log("PROBE-RAF done")
