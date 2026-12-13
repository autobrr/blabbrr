import assert from "node:assert/strict"

import { webkit } from "playwright-core"

import { baseUrl, openPage } from "./browser.mjs"

const useWebKit = process.argv.includes("--webkit")
const width = 440
const height = 956
const origin = new URL(baseUrl).origin
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/)
const { browser, context, page } = await openPage({ width, height }, { hasTouch: true, isMobile: true }, {
  engine: useWebKit ? webkit : undefined,
  prepare: async (context) => {
    await context.clock.install()
    await context.route("**/*", (route) => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  },
})
const cdp = useWebKit ? null : await context.newCDPSession(page)
async function touch(type, x) {
  if (cdp) {
    await cdp.send("Input.dispatchTouchEvent", { type, touchPoints: x === undefined ? [] : [{ x, y: 440 }] })
    return
  }
  await page.locator(".pane-chat").evaluate(async (chat, { type, x }) => {
    await new Promise(requestAnimationFrame)
    const event = new Event(type.toLowerCase(), { bubbles: true, cancelable: true })
    chat.dispatchEvent(Object.assign(event, { touches: x === undefined ? [] : [{ clientX: x, clientY: 440 }] }))
  }, { type, x })
}

async function swipeOpen(side, steps) {
  const left = side === "start"
  await page.waitForFunction(() => document.querySelector(".panes[data-shown='chat'] .pane-chat")?.getBoundingClientRect().left === 0, null, { timeout: 4_000 })
  const from = left ? 54 : width - 54
  await touch("touchStart", from)
  for (let i = 1; i <= steps; i++) {
    await touch("touchMove", from + (left ? 30 : -30) * i)
  }
  await touch("touchEnd")
}

async function delayedRelease(side) {
  const left = side === "start"
  for (const target of [side, "chat"]) {
    const result = await page.evaluate(({ right, opening }) => {
      const track = document.querySelector(".pane-track")
      const chat = track.querySelector(".pane-chat")
      const offset = () => Math.abs(chat.getBoundingClientRect().left)
      const width = track.querySelector(".pane-side").getBoundingClientRect().width
      const start = performance.now() - 155
      const send = (type, time, x) => {
        const event = new Event(type, { bubbles: true, cancelable: true })
        Object.defineProperty(event, "timeStamp", { value: time })
        track.dispatchEvent(Object.assign(event, { touches: x === undefined ? [] : [{ clientX: x, clientY: 400 }] }))
      }
      send("touchstart", start, right ? 50 : 390)
      send("touchmove", start + 60, right ? 150 : 290)
      const before = offset()
      send("touchend", start + 60)
      return { before, after: offset(), width, destination: opening ? width : 0 }
    }, { right: left === (target === side), opening: target !== "chat" })
    assert(result.before > 0 && result.before < result.width)
    assert(Math.abs(result.after - result.destination) < Math.abs(result.before - result.destination), "catch up on the release frame")
    await page.waitForFunction((target) => document.querySelector(".panes").dataset.shown === target, target, { timeout: 4000 })
  }
  assert.equal(await page.locator(".composer textarea").inputValue(), "unsent draft")
}

async function interruptOpening(side) {
  await swipeOpen(side, 8)
  await page.waitForFunction((side) => document.querySelector(".panes").dataset.landing === side, side, { timeout: 4_000 })
  await page.touchscreen.tap(side === "end" ? 22 : width - 22, 410)
  await page.waitForFunction(() => {
    const { shown, landing } = document.querySelector(".panes").dataset
    return shown === "chat" && landing === "chat" && document.querySelector(".pane-chat").getBoundingClientRect().left === 0
  }, null, { timeout: 4_000 })
  assert.equal(await page.locator(".composer textarea").inputValue(), "unsent draft")
  assert.equal(await page.locator(".stage-title h1").textContent(), "#help")
  console.log(side, "early tap returned to the same chat with the draft intact")
}

async function returnToChat(side, lateScroll = false) {
  const left = side === "start"
  await swipeOpen(side, 10)
  await page.waitForFunction((side) => document.querySelector(".panes").dataset.shown === side, side, { timeout: 4_000 })

  const inherited = await page.locator(".pane-track > *").evaluateAll((panes) =>
    panes.some((pane) => Number(getComputedStyle(pane).getPropertyValue("--pane-offset")) !== 0))

  await page.evaluate(({ side, lateScroll }) => {
    const box = document.querySelector(".panes")
    const chat = document.querySelector(".pane-chat")
    window.motion = []
    box.addEventListener("touchstart", () => {
      const samples = window.motion
      const sample = () => {
        const { left } = chat.getBoundingClientRect()
        const right = box.querySelector('[data-pane="start"]').getBoundingClientRect().right
        samples.push({ left: Math.round(left), seam: Math.round(left - right), shown: box.dataset.shown })
        if (lateScroll && samples.length === 28) box.scrollTo({ left: side === "end" ? 0 : box.scrollWidth, behavior: "instant" })
        if (samples.length < 54) requestAnimationFrame(sample)
      }
      sample()
    }, { once: true })
  }, { side, lateScroll })
  await page.clock.pauseAt(await page.evaluate(() => Date.now() + 1000))
  try {
    await page.touchscreen.tap(left ? width - 22 : 22, 410)
    await page.clock.runFor(54 * 16)
  } finally {
    await page.clock.resume()
  }
  await page.waitForFunction(() => window.motion.length === 54, null, { timeout: 4_000 })
  const samples = await page.evaluate(() => window.motion)
  const xs = samples.map(({ left }) => left)
  console.log(side, lateScroll ? "late scroll" : "tap", xs.join(","))
  assert(!inherited, "keep --pane-offset on the sliding track so each frame leaves chat, channels and members alone")
  assert.equal(xs.at(-1), 0)
  assert(xs.some((x) => Math.abs(x) > 1 && Math.abs(x) < Math.abs(xs[0]) - 2), "a tap slides back through intermediate positions")
  assert(xs.every((x, i) => (left ? x : -x) >= -1 && (i === 0 || Math.abs(x) <= Math.abs(xs[i - 1]) + 1)), "chat never reverses direction or passes the center")
  assert(samples.every(({ seam, shown }) => Math.abs(seam) <= 1 && (shown === side || shown === "chat")), "the panels stay together and the opposite panel never opens")
  assert.equal(await page.locator(".panes").getAttribute("data-shown"), "chat")
}

async function keyboard() {
  await page.locator(".members-list").waitFor({ state: "attached", timeout: 4_000 })
  const field = page.locator(".composer textarea")
  await field.tap()
  await field.fill("unsent draft")
  const { frames, inherited } = await page.evaluate(async () => {
    const frames = []
    const inherited = new Set()
    const lists = [".timeline", ".sidebar-scroll", ".members-list"]
    const variables = ["--visible-height", "--visible-top", "--keyboard-height", "--bottom-inset"]
    for (const [height, top] of [[770, 160], [548, 408], [548, 0], [548, 408], [780, 110], [956, 0]]) {
      Object.defineProperties(visualViewport, {
        height: { configurable: true, value: height },
        offsetTop: { configurable: true, value: top },
      })
      visualViewport.dispatchEvent(new Event("resize"))
      visualViewport.dispatchEvent(new Event("scroll"))
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
      const header = document.querySelector(".stage-head").getBoundingClientRect()
      const composer = document.querySelector(".composer").getBoundingClientRect()
      frames.push([Math.round(header.top - top), Math.round(composer.bottom - top - height), Math.round(composer.left)])
      for (const selector of lists) {
        const style = getComputedStyle(document.querySelector(selector))
        for (const name of variables) {
          if (style.getPropertyValue(name).trim()) inherited.add(`${selector} ${name}`)
        }
      }
    }
    delete visualViewport.height
    delete visualViewport.offsetTop
    visualViewport.dispatchEvent(new Event("resize"))
    return { frames, inherited: [...inherited] }
  })
  console.log("keyboard offsets", JSON.stringify(frames))
  assert.deepEqual(inherited, [], "keyboard movement must leave the styles of messages, rooms and members alone")
  assert(frames.flat().every((offset) => Math.abs(offset) <= 1), "the header and composer stay against the edges of the visible viewport")
  assert.equal(await field.inputValue(), "unsent draft")
  assert(await field.evaluate((field) => document.activeElement === field))
}

try {
  await page.getByRole("button", { name: "Show networks and channels" }).tap()
  await page.locator(".room:has-text('#help')").tap()
  await page.waitForFunction(() => document.querySelector(".panes").dataset.shown === "chat" && document.querySelector(".stage-title h1").textContent === "#help")
  const failures = []
  for (const check of [
    () => returnToChat("start"),
    () => returnToChat("end"),
    keyboard,
    () => delayedRelease("start"),
    () => delayedRelease("end"),
    () => interruptOpening("end"),
    () => interruptOpening("start"),
    () => returnToChat("end", true),
    () => returnToChat("start", true),
  ]) {
    try {
      await check()
    } catch (error) {
      failures.push(`${check.toString()} — ${error.message}`)
    }
  }
  assert.deepEqual(failures, [])
} finally {
  await browser.close()
}
console.log(`viewport${browser.browserType() === webkit ? " --webkit" : ""} check passed`)
