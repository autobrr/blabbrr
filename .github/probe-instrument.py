import sys

source, target = sys.argv[1], sys.argv[2]
text = open(source).read()


def swap(old, new):
    global text
    assert text.count(old) == 1, old
    text = text.replace(old, new)


swap(
    "      const frames = []\n      const longTasks = []\n",
    """      const frames = []
      const longTasks = []
      const moves = []
      const added = []
      const loafs = []
      const onMove = (event) => moves.push([performance.now(), event.timeStamp])
      window.addEventListener("touchmove", onMove, { passive: true, capture: true })
      const rowWatch = new MutationObserver((records) => added.push([performance.now(), records.length]))
      rowWatch.observe(chat, { childList: true, subtree: true })
      let frameWatch = null
      if (typeof PerformanceObserver !== "undefined" && PerformanceObserver.supportedEntryTypes?.includes("long-animation-frame")) {
        frameWatch = new PerformanceObserver((list) => {
          for (const entry of list.getEntries()) {
            loafs.push({
              start: entry.startTime, dur: entry.duration, render: entry.renderStart, layout: entry.styleAndLayoutStart, blocking: entry.blockingDuration,
              scripts: entry.scripts.map((s) => ({ invoker: s.invoker, type: s.invokerType, fn: s.sourceFunctionName, at: s.startTime, dur: s.duration, forced: s.forcedStyleAndLayoutDuration })),
            })
          }
        })
        frameWatch.observe({ type: "long-animation-frame" })
      }
""",
)
swap(
    "        frames.push({ at: now, left, released: releasedAt !== null })\n",
    "        frames.push({ at: now, left, released: releasedAt !== null, ran: performance.now(), heap: performance.memory ? performance.memory.usedJSHeapSize : 0 })\n",
)
swap("        if (settled) {\n          finish()\n          const first = frames.findIndex", "        if (settled) {\n          const first = frames.findIndex")
swap(
    """          done({
            frames: motion.length,
            dragMoved,
            glideMoved,
            dragGap: Math.round(dragGap),
            glideGap: Math.round(glideGap),
            maxGap: Math.round(Math.max(dragGap, glideGap)),
            longestTask: Math.round(Math.max(0, ...motionTasks)),
          })
          return
""",
    """          const result = {
            frames: motion.length,
            dragMoved,
            glideMoved,
            dragGap: Math.round(dragGap),
            glideGap: Math.round(glideGap),
            maxGap: Math.round(Math.max(dragGap, glideGap)),
            longestTask: Math.round(Math.max(0, ...motionTasks)),
          }
          const round = (value) => Math.round(value * 10) / 10
          const from = (motion[0]?.at ?? now) - 200
          setTimeout(() => {
            finish()
            window.removeEventListener("touchmove", onMove, { capture: true })
            rowWatch.disconnect()
            frameWatch?.disconnect()
            done({
              ...result,
              detail: {
                released: releasedAt === null ? null : round(releasedAt - from),
                frames: frames.filter((f) => f.at >= from).map((f) => [round(f.at - from), round(f.ran - f.at), f.left, f.released ? 1 : 0, Math.round(f.heap / 1e5) / 10]),
                moves: moves.filter((m) => m[0] >= from).map((m) => [round(m[0] - from), round(m[0] - m[1])]),
                added: added.filter((a) => a[0] >= from).map((a) => [round(a[0] - from), a[1]]),
                tasks: longTasks.filter((t) => t.start >= from).map((t) => [round(t.start - from), round(t.dur)]),
                loafs: loafs.filter((l) => l.start + l.dur >= from).map((l) => ({
                  at: round(l.start - from), dur: round(l.dur), render: round(l.render - from), layout: round(l.layout - from), blocking: round(l.blocking),
                  scripts: l.scripts.map((s) => ({ ...s, at: round(s.at - from), dur: round(s.dur), forced: round(s.forced) })),
                })),
              },
            })
          }, 400)
          return
""",
)
swap(
    "  const stats = await page.evaluate(() => window.swipeTrace)\n",
    "  const stats = await page.evaluate(() => window.swipeTrace)\n  console.log(\"DETAIL \" + side + \" \" + JSON.stringify(stats.detail))\n",
)
swap(
    "const cdp = await context.newCDPSession(page)\n",
    """const cdp = await context.newCDPSession(page)
const probeSession = await browser.newBrowserCDPSession()
const probeGpu = async (label) => {
  const info = await probeSession.send("SystemInfo.getInfo")
  console.log("GPUINFO " + label + " " + JSON.stringify({ devices: info.gpu.devices.map((d) => [d.vendorString, d.deviceString, d.driverVendor, d.driverVersion].join("|")), renderer: info.gpu.auxAttributes?.glRenderer ?? null, features: info.gpu.featureStatus }))
}
const probeCpu = async () => Object.fromEntries((await probeSession.send("SystemInfo.getProcessInfo")).processInfo.map((p) => [p.type + ":" + p.id, p.cpuTime]))
await probeGpu("early")
""",
)
swap(
    """const longSwipes = [
  ["channels", await swipeFrames("start")],
  ["people", await swipeFrames("end")],
]
""",
    """await probeGpu("late")
const cpuBefore = await probeCpu()
const longSwipes = [
  ["channels", await swipeFrames("start")],
  ["people", await swipeFrames("end")],
]
const cpuAfter = await probeCpu()
console.log("PROCS " + JSON.stringify(Object.fromEntries(Object.entries(cpuAfter).map(([k, v]) => [k, Math.round((v - (cpuBefore[k] ?? 0)) * 1000)]))))
""",
)
open(target, "w").write(text)
