import sys

src, dst = sys.argv[1], sys.argv[2]
s = open(src).read()

logger = r'''() => {
  window.__log = []
  const now = performance.now.bind(performance)
  const t0 = now()
  const note = (kind, detail) => {
    window.__log.push([Math.round(now() - t0), kind, detail])
    if (window.__log.length > 500) window.__log.shift()
  }
  window.__note = note
  const scroller = document.querySelector(".scroller")
  const name = (node) => node && node.tagName ? node.tagName.toLowerCase() + "." + String(node.className).slice(0, 24) : String(node)
  const rowOf = (node) => node && node.closest ? node.closest("[data-row]")?.dataset.row ?? null : null
  window.__scrolls = []
  window.__firstClick = -1
  scroller.addEventListener("scroll", () => {
    note("scroll", Math.round(scroller.scrollTop))
    window.__scrolls.push(Math.round(scroller.scrollTop))
  }, { passive: true })
  document.addEventListener("click", () => {
    if (window.__firstClick < 0) window.__firstClick = window.__scrolls.length
  }, true)
  for (const type of ["mousemove", "mousedown", "mouseup", "click"]) {
    document.addEventListener(type, (event) => note(type, [Math.round(event.clientX), Math.round(event.clientY), name(event.target), rowOf(event.target)]), true)
  }
  document.addEventListener("mouseover", (event) => note("over", [name(event.target), rowOf(event.target)]), true)
  document.addEventListener("mouseout", (event) => note("out", [name(event.target), rowOf(event.target)]), true)
  new MutationObserver((list) => {
    for (const change of list) {
      for (const node of change.addedNodes) if (node.nodeType === 1) note("added", [name(node), rowOf(node) ?? rowOf(change.target)])
      for (const node of change.removedNodes) if (node.nodeType === 1) note("removed", [name(node), rowOf(change.target)])
    }
  }).observe(scroller, { childList: true, subtree: true })
  new ResizeObserver((entries) => note("resize", entries.map((entry) => [name(entry.target), Math.round(entry.contentRect.width), Math.round(entry.contentRect.height)]))).observe(scroller)
  const inner = scroller.firstElementChild
  if (inner) new ResizeObserver((entries) => note("content", entries.map((entry) => [Math.round(entry.contentRect.height)]))).observe(inner)
  window.addEventListener("resize", () => note("window", [innerWidth, innerHeight]))
}'''

dump = r'''() => {
  const scroller = document.querySelector(".scroller")
  const row = document.querySelector('[data-row="m84"]')
  const rect = (node) => {
    if (!node) return null
    const box = node.getBoundingClientRect()
    return [Math.round(box.left), Math.round(box.top), Math.round(box.width), Math.round(box.height)]
  }
  const actions = row?.querySelector(".row-actions")
  return {
    scroll: [Math.round(scroller.scrollTop), scroller.scrollHeight, scroller.clientHeight],
    scroller: rect(scroller),
    row: rect(row),
    actions: rect(actions),
    display: actions ? getComputedStyle(actions).display : null,
    copy: rect(row?.querySelector("button.copy")),
    hovered: [...document.querySelectorAll(".row:hover")].map((node) => node.dataset.row),
    rows: [...document.querySelectorAll("[data-row]")].slice(-5).map((node) => [node.dataset.row, rect(node)]),
    late: window.__firstClick < 0 ? null : window.__scrolls.slice(window.__firstClick),
    log: window.__log.slice(-90),
  }
}'''

start = s.index("async function copyFeedback(url) {")
end = s.index("\nasync function directNames", start)
body = s[start:end]
first = "  try {\n    const row = page.locator('[data-row=\"m84\"]')\n"
assert first in body
body = body.replace(first, "  try {\n    await page.evaluate(" + logger + ")\n    const row = page.locator('[data-row=\"m84\"]')\n")
last = "    return labels\n  } finally {"
assert last in body
body = body.replace(last, "    globalThis.lastDump = await page.evaluate(" + dump + ")\n    return labels\n  } catch (error) {\n    globalThis.lastDump = await page.evaluate(" + dump + ").catch(() => null)\n    throw error\n  } finally {")
assert body.count("await copy.click()") >= 2 or body.count("await press()") >= 2
body = body.replace("await copy.click()", "await copy.click({ timeout: 5000 })")
body = body.replace("await copy.waitFor()", "await copy.waitFor({ timeout: 5000 })")
s = s[:start] + body + s[end:]

cut = s.index('server.listen(0, "127.0.0.1")')
tail = '''server.listen(0, "127.0.0.1")
await once(server, "listening")
const channel = { ...north, buffers: [{ ...north.buffers[0], kind: "channel", name: "#test" }, north.buffers[1]] }
roster = Array.from({ length: 16 }, (_, i) => ({ nick: "guest" + i }))
const arrivals = [85, 86].map((id) => ({ ...messages[83], id, text: "Line " + id, ts: today + id * 1000 }))
let failed = 0
const rounds = Number(process.env.ROUNDS ?? 20)
const label = process.env.LABEL ?? "loop"
for (let round = 0; round < rounds; round++) {
  failure = undefined
  historyLines = messages
  stageStream = controlledStream([channel, arrivals[0]])
  settingsReads = 0
  const began = Date.now()
  try {
    await copyFeedback("http://127.0.0.1:" + server.address().port)
    console.log("COPY", label, "round", round, "ok", Date.now() - began, "late", JSON.stringify(globalThis.lastDump?.late))
  } catch (error) {
    failed++
    const dump = globalThis.lastDump
    console.log("COPY", label, "round", round, "FAIL", Date.now() - began, "late", JSON.stringify(dump?.late), "hovered", JSON.stringify(dump?.hovered), String(error.message).slice(0, 300).split("\\n").join(" | "))
  }
}
console.log("COPY-LOOP", label, "failed", failed, "of", rounds)
server.close()
server.closeAllConnections()
'''
open(dst, "w").write(s[:cut] + tail)
