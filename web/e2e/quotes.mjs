import { openPage } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, page, problems } = await openPage({ width: 1280, height: 800 })
await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
const tag = Date.now().toString(36)
const lines = [`> first quoted line ${tag}`, `> second quoted line ${tag}`, `>greentext ${tag}`, `plain answer ${tag}`]
for (const line of lines) {
  await page.fill(".composer textarea", line)
  await page.keyboard.press("Enter")
  await page.waitForFunction((text) => [...document.querySelectorAll(".row[data-row^='m'] .text")].some((found) => found.textContent?.includes(text)), line.slice(line.indexOf(" ") + 1))
}
const look = await page.evaluate((tag) => {
  const rows = [...document.querySelectorAll(".row[data-row^='m']")].filter((row) => row.textContent?.includes(tag)).slice(-4)
  return rows.map((row) => {
    const body = row.querySelector(".body")
    const bar = getComputedStyle(body, "::before")
    const box = body.getBoundingClientRect()
    return {
      quote: row.hasAttribute("data-quote"),
      text: row.querySelector(".text")?.textContent ?? "",
      bar: bar.content !== "none" && bar.content !== "normal" ? { top: Math.round(box.top + parseFloat(bar.top)), bottom: Math.round(box.bottom - parseFloat(bar.bottom)) } : null,
    }
  })
}, tag)
const [first, second, green, plain] = look
check(
  first?.quote && second?.quote && !green?.quote && !plain?.quote,
  "lines that start with the mark and a space read as quotes, greentext and plain lines do not",
  JSON.stringify(look.map((row) => row.quote)),
)
check(first?.text === `first quoted line ${tag}` && green?.text === `>greentext ${tag}`, "the mark itself is not shown on a quote, and greentext keeps its arrow", `${first?.text} | ${green?.text}`)
check(first?.bar !== null && second?.bar !== null && Math.abs(first.bar.bottom - second.bar.top) <= 1, "back-to-back quote lines share one unbroken bar", JSON.stringify([first?.bar, second?.bar]))
check(plain?.bar === null, "the answer below the quote has no bar")
if (shots !== null) {
  const rows = page.locator(".row[data-row^='m']", { hasText: tag })
  const top = await rows.first().boundingBox()
  const bottom = await rows.last().boundingBox()
  await page.screenshot({ path: `${shots}/quotes.png`, clip: { x: top.x, y: top.y - 4, width: top.width, height: bottom.y + bottom.height - top.y + 8 } })
}
const noise = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "the console stays clean", noise.join(" | "))
await browser.close()
console.log(failures.length === 0 ? "quotes check passed" : `quotes check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
