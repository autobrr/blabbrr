import assert from "node:assert/strict"

import { baseUrl, openPage } from "./browser.mjs"

const width = 440
const height = 956
const origin = new URL(baseUrl).origin
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/)
const { browser, context, page } = await openPage({ width, height }, { hasTouch: true, isMobile: true }, {
  prepare: async (context) => {
    await context.route("**/*", (route) => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  },
})
const cdp = await context.newCDPSession(page)
const touch = (type, x) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints: x === undefined ? [] : [{ x, y: 440 }] })

async function returnToChat(side) {
  const left = side === "start"
  await page.waitForFunction(() => document.querySelector(".panes:not([data-gliding]) .pane-chat")?.getBoundingClientRect().left === 0)
  const from = left ? 54 : width - 54
  await touch("touchStart", from)
  for (let i = 1; i <= 10; i++) {
    await touch("touchMove", from + (left ? 30 : -30) * i)
  }
  await touch("touchEnd")
  await page.waitForFunction((side) => document.querySelector(".panes").dataset.shown === side, side, { timeout: 4_000 })

  await page.evaluate(() => {
    const box = document.querySelector(".panes")
    const chat = document.querySelector(".pane-chat")
    window.motion = []
    box.addEventListener("touchstart", () => {
      const samples = window.motion
      const sample = () => {
        const { left } = chat.getBoundingClientRect()
        samples.push({ left: Math.round(left), scroll: Math.round(box.scrollLeft), offset: Math.round(left + box.scrollLeft) })
        if (samples.length < 32) requestAnimationFrame(sample)
      }
      sample()
    }, { once: true })
  })
  await page.touchscreen.tap(left ? width - 22 : 22, 410)
  await page.waitForFunction(() => window.motion.length === 32, null, { timeout: 4_000 })
  const samples = await page.evaluate(() => window.motion)
  const xs = samples.map(({ left }) => left)
  console.log(side, xs.join(","), "origin", [...new Set(samples.map(({ offset }) => offset))])
  assert.equal(xs.at(-1), 0)
  assert(xs.some((x) => Math.abs(x) > 1 && Math.abs(x) < Math.abs(xs[0]) - 2), "a tap slides back through intermediate positions")
  assert(xs.every((x, i) => (left ? x : -x) >= -1 && (i === 0 || Math.abs(x) <= Math.abs(xs[i - 1]) + 1)), "chat never reverses direction or passes the center")
  assert(samples.every(({ offset }) => Math.abs(offset - samples[0].offset) <= 1), "the chat stays attached to the horizontal scroll position")
  assert.equal(await page.locator(".panes").getAttribute("data-shown"), "chat")
}

async function keyboard() {
  const field = page.locator(".composer textarea")
  await field.tap()
  await field.fill("unsent draft")
  const frames = await page.evaluate(async () => {
    const frames = []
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
    }
    delete visualViewport.height
    delete visualViewport.offsetTop
    visualViewport.dispatchEvent(new Event("resize"))
    return frames
  })
  console.log("keyboard offsets", JSON.stringify(frames))
  assert(frames.flat().every((offset) => Math.abs(offset) <= 1), "the header and composer stay against the edges of the visible viewport")
  assert.equal(await field.inputValue(), "unsent draft")
  assert(await field.evaluate((field) => document.activeElement === field))
}

try {
  await page.getByRole("button", { name: "Show networks and channels" }).tap()
  await page.locator(".room:has-text('#help')").tap()
  await page.waitForFunction(() => document.querySelector(".panes").dataset.shown === "chat" && document.querySelector(".stage-title h1").textContent === "#help")
  const failures = []
  for (const check of [() => returnToChat("start"), () => returnToChat("end"), keyboard]) {
    try {
      await check()
    } catch (error) {
      failures.push(error.message)
    }
  }
  assert.deepEqual(failures, [])
} finally {
  await browser.close()
}
