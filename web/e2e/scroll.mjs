import { openPage } from "./browser.mjs"
import { visitLounge } from "./visitor.mjs"

const viewport = process.argv.includes("--phone") ? { width: 390, height: 844 } : { width: 1280, height: 800 }
const options = process.argv.includes("--phone") ? { deviceScaleFactor: 3, isMobile: true, hasTouch: true } : {}
const pageDelayMs = Number(process.env.BLABBRR__PAGE_DELAY ?? 0)
const slowPages = async (context) => {
  await context.route(/\/api\/buffers\/\d+\/messages\?/, async (route) => {
    if (route.request().method() === "GET") {
      await new Promise((resolve) => setTimeout(resolve, pageDelayMs))
    }
    await route.continue()
  })
}
const { browser, page, problems } = await openPage(viewport, options, { prepare: pageDelayMs > 0 ? slowPages : undefined })
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const state = (thenScrollUp = 0) =>
  page.evaluate((up) => {
    const box = document.querySelector(".scroller")
    const top = box.getBoundingClientRect().top
    const rows = [...box.querySelectorAll("[data-row^='m']")]
    const first = rows.find((row) => row.getBoundingClientRect().bottom > top + 1)
    const seen = {
      scrollTop: box.scrollTop,
      rows: rows.length,
      chunks: box.querySelectorAll(".chunk").length,
      anchor: first?.dataset.row ?? null,
      toTop: Math.round(box.scrollHeight - box.clientHeight + box.scrollTop),
      toBottom: Math.round(-box.scrollTop),
      anchorTop: first === undefined ? null : first.getBoundingClientRect().top - top,
      firstId: Number(rows[0]?.dataset.row.slice(1)),
      lastId: Number(rows.at(-1)?.dataset.row.slice(1)),
    }
    box.scrollTop -= up
    return seen
  }, thenScrollUp)

const frames = (count) => page.evaluate((wanted) => new Promise((resolve) => {
  let left = wanted
  const tick = () => (--left <= 0 ? resolve() : requestAnimationFrame(tick))
  requestAnimationFrame(tick)
}), count)

const settle = async () => {
  await frames(3)
  await page.waitForFunction(() => document.querySelector(".content")?.hasAttribute("data-settling") !== true, null, { timeout: 5000 })
  await frames(2)
}

if (viewport.width < 800) {
  await page.click("[aria-label='Show networks and channels']")
}
const room = process.env.BLABBRR__ROOM ?? "#lounge"
await page.locator(".room", { hasText: room }).first().click()
await page.waitForFunction((name) => document.querySelector(".stage-title h1")?.textContent === name, room)
await page.waitForFunction(() => document.querySelectorAll(".scroller [data-row^='m']").length >= 20, null, { timeout: 15_000 })
await settle()
const bufferId = await page.evaluate(() => Number(localStorage.getItem("snug.lastRoom")))

await page.evaluate(() => {
  window.blabbrrFrames = []
  window.blabbrrLongTasks = []
  window.blabbrrScrollPhases = []
  new PerformanceObserver((list) => window.blabbrrLongTasks.push(...list.getEntries())).observe({ type: "longtask" })
  let last = performance.now()
  const tick = (now) => {
    window.blabbrrFrames.push(now - last)
    last = now
    requestAnimationFrame(tick)
  }
  requestAnimationFrame(tick)
})

const phase = (name) => page.evaluate((name) => {
  window.blabbrrScrollPhases.push(performance.mark(name))
}, name)

const trace = process.env.BLABBRR__TRACE
if (trace !== undefined) {
  await browser.startTracing(page, {
    path: `${trace}-${viewport.width < 800 ? "phone" : "desktop"}.json`,
    categories: ["devtools.timeline", "disabled-by-default-devtools.timeline", "toplevel", "v8.execute"],
  })
}

const guest = process.env.BLABBRR__SIM ? await visitLounge(page, "scrollGuest") : null
if (guest) {
  await page.exposeFunction("sendWhileReading", () => guest.send("PRIVMSG #lounge :a new line while reading"))
}
let start = await state()
check(start.scrollTop === 0, "opens at the newest message")

const holdStill = () => page.evaluate(() => new Promise((resolve) => {
  const box = document.querySelector(".scroller")
  const top = box.getBoundingClientRect().top
  const row = [...box.querySelectorAll("[data-row^='m']")].find((entry) => entry.getBoundingClientRect().bottom > top + 1)
  const origin = row.getBoundingClientRect().top
  const rowsBefore = box.querySelectorAll("[data-row^='m']").length
  let worst = 0
  window.sendWhileReading?.()
  const until = performance.now() + 6000
  const tick = () => {
    worst = Math.max(worst, Math.abs(row.getBoundingClientRect().top - origin))
    if (!row.isConnected) {
      resolve({ worst: Infinity, grew: 0 })
    } else if (performance.now() > until) {
      resolve({ worst, grew: box.querySelectorAll("[data-row^='m']").length - rowsBefore })
    } else {
      requestAnimationFrame(tick)
    }
  }
  requestAnimationFrame(tick)
}))

await phase("reading near the latest message")
await page.evaluate((delta) => {
  document.querySelector(".scroller").scrollTop -= delta
}, viewport.height * 2)
await settle()
const near = await holdStill()
check(near.worst <= 0.5 && near.grew > 0, "new messages arrive below without moving what is being read", `${near.grew} rows arrived, worst ${near.worst.toFixed(2)} px in 6 s`)
check(/new (message|mention)/.test((await page.locator(".pill-bottom").textContent()) ?? ""), "the new-message count shows while reading back", (await page.locator(".pill-bottom").textContent()) ?? "")

await phase("flinging to the top")
const flung = await page.evaluate(() => new Promise((resolve) => {
  const box = document.querySelector(".scroller")
  const rowsBefore = box.querySelectorAll("[data-row^='m']").length
  box.scrollTop = -1e9
  requestAnimationFrame(() => requestAnimationFrame(() => {
    const top = box.getBoundingClientRect().top
    const row = [...box.querySelectorAll("[data-row^='m']")].find((entry) => entry.getBoundingClientRect().bottom > top + 1)
    const origin = row.getBoundingClientRect().top
    let worst = 0
    const until = performance.now() + 2500
    const tick = () => {
      worst = Math.max(worst, Math.abs(row.getBoundingClientRect().top - origin))
      if (performance.now() > until) {
        const rows = [...box.querySelectorAll("[data-row^='m']")]
        resolve({ worst, above: rows.indexOf(row), grew: rows.length - rowsBefore })
      } else {
        requestAnimationFrame(tick)
      }
    }
    requestAnimationFrame(tick)
  }))
}))
check(flung.worst <= 0.5 && flung.above > 0, "flinging to the top edge loads more above without dragging the view along", `${flung.above} rows loaded above, worst ${flung.worst.toFixed(2)} px`)
check(flung.grew <= 320, "loading stops once there is enough above", `${flung.grew} rows added`)

const step = Math.round(viewport.height * 0.8)
let worstDrift = 0
let worstStep = ""
let stalls = 0
let stallDetail = ""
let maxRows = 0
let maxChunks = 0
let unanchored = 0
const fewestUpSteps = 220
const mostUpSteps = 900
const wantedBack = 2000
let upSteps = 0
await phase("paging back")
const upStarted = performance.now()
const pacedPxPerSecond = Number(process.env.BLABBRR__SCROLL_SPEED ?? 0)
for (let back = 0; upSteps < fewestUpSteps || (back <= wantedBack && upSteps < mostUpSteps); upSteps++) {
  if (pacedPxPerSecond > 0) {
    const due = upStarted + (upSteps * step * 1000) / pacedPxPerSecond
    await new Promise((resolve) => setTimeout(resolve, Math.max(due - performance.now(), 0)))
  }
  const before = await state(step)
  await frames(2)
  const after = await page.evaluate((key) => {
    const box = document.querySelector(".scroller")
    const row = box.querySelector(`[data-row="${key}"]`)
    return { top: row === null ? null : row.getBoundingClientRect().top - box.getBoundingClientRect().top, scrollTop: box.scrollTop }
  }, before.anchor)
  if (before.toTop < step) {
    stalls++
    stallDetail ||= `first at step ${upSteps}, ${before.toTop} px left above`
  }
  const moved = Math.min(step, before.toTop)
  if (after.top === null) {
    unanchored++
  } else if (Math.abs(after.top - before.anchorTop - moved) > worstDrift) {
    worstDrift = Math.abs(after.top - before.anchorTop - moved)
    worstStep = `step ${upSteps}: scrollTop ${Math.round(before.scrollTop)} to ${Math.round(after.scrollTop)}, ids ${before.firstId}-${before.lastId}`
  }
  const now = await state()
  maxRows = Math.max(maxRows, now.rows)
  maxChunks = Math.max(maxChunks, now.chunks)
  back = start.firstId - now.firstId
}
const upPxPerSecond = Math.round((upSteps * step * 1000) / (performance.now() - upStarted))
await settle()
const far = await state()
check(worstDrift <= 1, "a row keeps its place while older pages load and newer ones are dropped", `worst drift ${worstDrift.toFixed(2)} px over ${upSteps} steps${worstDrift > 1 ? `, ${worstStep}` : ""}`)
check(stalls === 0, "older lines arrive before the reader scrolls up to the top of what is loaded", `${stalls} of ${upSteps} steps reached it at ${upPxPerSecond} px/s${stalls > 0 ? `, ${stallDetail}` : ""}`)
check(unanchored === 0, "the row under the reader's eye is never unmounted", `${unanchored} steps lost it`)
check(maxRows <= 800 && maxChunks <= 16, "the page keeps a bounded number of rows", `at most ${maxRows} rows in ${maxChunks} chunks`)
check(far.lastId < start.lastId, "newer messages were dropped from the page while reading far back", `newest shown ${far.lastId}, was ${start.lastId}`)
check(start.firstId - far.firstId > 1600, "scrolled thousands of messages back", `${start.firstId - far.firstId} ids`)

await phase("holding still in history")
const held = await holdStill()
guest?.close()
check(held.worst <= 0.5, "nothing moves while the reader holds still and the channel keeps talking", `worst ${held.worst.toFixed(2)} px in 6 s`)

const contiguous = async () => {
  await phase("checking message order")
  const shown = await page.evaluate(() => [...document.querySelectorAll(".scroller [data-row^='m']")].map((row) => Number(row.dataset.row.slice(1))))
  const expected = []
  let cursor = shown[0] - 1
  while (expected.length < shown.length) {
    const response = await page.evaluate(async ([buffer, after]) => (await fetch(`/api/buffers/${buffer}/messages?after=${after}&limit=200`)).json(), [bufferId, cursor])
    if (response.messages.length === 0) {
      break
    }
    expected.push(...response.messages.filter((message) => ["message", "action", "notice", "topic", "kick", "error"].includes(message.kind)).map((message) => message.id))
    cursor = response.messages.at(-1).id
  }
  return { shown, same: shown.every((id, index) => id === expected[index]) }
}
let run = await contiguous()
check(run.same && run.shown.length > 0, "the rows on the page are exactly the server's messages, in order, with no gap", `${run.shown.length} rows`)

const pill = page.locator(".pill-bottom")
check(await pill.isVisible(), "a jump-to-latest control shows while reading back", (await pill.textContent()) ?? "")

await phase("paging forward")
const downSteps = 60
worstDrift = 0
for (let index = 0; index < downSteps; index++) {
  const before = await state(-step)
  await frames(2)
  const after = await page.evaluate((key) => {
    const box = document.querySelector(".scroller")
    const row = box.querySelector(`[data-row="${key}"]`)
    return { top: row === null ? null : row.getBoundingClientRect().top - box.getBoundingClientRect().top, scrollTop: box.scrollTop }
  }, before.anchor)
  if (after.top !== null) {
    worstDrift = Math.max(worstDrift, Math.abs(before.anchorTop - after.top - Math.min(step, before.toBottom)))
  }
}
await settle()
check(worstDrift <= 1, "a row keeps its place while scrolling forward through history", `worst drift ${worstDrift.toFixed(2)} px over ${downSteps} steps`)
run = await contiguous()
check(run.same, "still no gap after paging forward", `${run.shown.length} rows`)

await phase("jump to latest")
await pill.click()
await settle()
await page.waitForFunction(() => document.querySelector(".scroller").scrollTop === 0, null, { timeout: 5000 })
const home = await state()
const head = await page.evaluate(async (buffer) => (await fetch(`/api/buffers/${buffer}/messages?limit=1`)).json(), bufferId)
check(home.scrollTop === 0 && home.lastId >= head.messages[0].id - 2, "jump to latest lands on the newest message", `shown ${home.lastId}, server ${head.messages[0].id}`)
await page.waitForTimeout(1500)
check(!(await pill.isVisible()), "the jump control goes away at the bottom")

const perf = await page.evaluate(() => {
  const sorted = [...window.blabbrrFrames].sort((left, right) => left - right)
  const longest = window.blabbrrLongTasks.sort((left, right) => right.duration - left.duration)[0]
  return {
    frames: sorted.length,
    median: sorted[Math.floor(sorted.length / 2)],
    p99: sorted[Math.floor(sorted.length * 0.99)],
    worst: sorted.at(-1),
    longTasks: window.blabbrrLongTasks.length,
    longestTask: longest?.duration ?? 0,
    longestPhase: longest ? window.blabbrrScrollPhases.findLast((mark) => mark.startTime <= longest.startTime)?.name ?? "setup" : null,
    heapMB: performance.memory === undefined ? null : Math.round(performance.memory.usedJSHeapSize / 1048576),
    domNodes: document.querySelectorAll("*").length,
  }
})
console.log("frames", JSON.stringify(perf))
const where = perf.longestPhase ? ` during ${perf.longestPhase}` : ""
check(perf.longestTask < 100, "no long freeze while scrolling", `${perf.longTasks} long tasks, longest ${Math.round(perf.longestTask)} ms${where}`)

const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(real.length === 0, "no console errors", real.join(" | "))
if (trace !== undefined) {
  await browser.stopTracing()
}
await browser.close()
console.log(failures.length === 0 ? `scroll${page.viewportSize().width === 390 ? " --phone" : ""} check passed` : `scroll check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
