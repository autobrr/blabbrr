import { openPage } from "./browser.mjs"
import { ircVisitor } from "./visitor.mjs"

const shots = process.argv[2] ?? null
const { browser, page, problems } = await openPage()
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

await page.click(".room:has-text('#announce')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#announce")
await page.waitForFunction(async () => {
  const id = localStorage.getItem("snug.lastRoom")
  const roster = await fetch(`api/buffers/${id}/members`)
  return roster.ok && (await roster.json()).members.some((member) => member.nick === "Announcer")
}, null, { polling: 100 })

const rows = page.locator(".timeline .row[data-row^='m'] .text")
await rows.first().waitFor()
const tag = Date.now().toString(36)
const bot = ircVisitor("ColourBot")
try {
  await bot.ready
  bot.send("JOIN #announce")
  bot.send(`PRIVMSG #announce :\x02\x0307New release:\x0f \x0309Harbor ${tag}\x03 \x0314-\x03 Changes: \x0305a new manual\x03 \x0314-\x03 \x0312https://releases.test/harbor/42\x03`)
  bot.send(`PRIVMSG #announce :\x0309,12Help wanted: \x0313,12'River ${tag}' \x0309,12- \x0300,12https://projects.test/river \x0309,12- \x0300,12docs translation testing`)
  const release = rows.filter({ hasText: `Harbor ${tag}` })
  const wanted = rows.filter({ hasText: `River ${tag}` })
  await release.waitFor()
  await wanted.waitFor()
  const live = await release.evaluate((row) => ({
    coloured: row.querySelectorAll(".irc[data-fg]").length,
    bold: row.querySelector(".irc[data-bold]")?.textContent ?? null,
  }))
  check(live.coloured >= 3 && live.bold === "New release:", "an announce line that arrives while you watch shows its colours and bold", JSON.stringify(live))
  check((await wanted.locator(".irc[data-bg]").count()) > 0, "a line with a background colour from the bot shows up")
  bot.send(`PRIVMSG #announce :שלום לכולם ${tag}!`)
  const hebrew = rows.filter({ hasText: "שלום לכולם" })
  await hebrew.waitFor()
  const gaps = await hebrew.evaluate((text) => {
    const range = document.createRange()
    range.selectNodeContents(text)
    const line = range.getBoundingClientRect()
    const mark = document.createRange()
    const end = text.lastChild
    mark.setStart(end, end.data.length - 1)
    mark.setEnd(end, end.data.length)
    const box = text.getBoundingClientRect()
    return { start: box.right - line.right, end: mark.getBoundingClientRect().left - line.left }
  })
  check(Math.abs(gaps.start) < 1 && Math.abs(gaps.end) < 1, "a Hebrew line starts on the right and ends with its exclamation mark on the left", JSON.stringify(gaps))
} finally {
  bot.close()
}

const facts = () =>
  page.evaluate(() => {
    const canvas = document.createElement("canvas")
    canvas.width = canvas.height = 1
    const paint = canvas.getContext("2d", { willReadFrequently: true })
    const rgb = (colour) => {
      paint.clearRect(0, 0, 1, 1)
      paint.fillStyle = colour
      paint.fillRect(0, 0, 1, 1)
      return [...paint.getImageData(0, 0, 1, 1).data.slice(0, 3)]
    }
    const luminance = (colour) => {
      const [r, g, b] = rgb(colour).map((value) => {
        const unit = value / 255
        return unit <= 0.04045 ? unit / 12.92 : ((unit + 0.055) / 1.055) ** 2.4
      })
      return 0.2126 * r + 0.7152 * g + 0.0722 * b
    }
    const contrast = (a, b) => {
      const [light, dark] = [luminance(a), luminance(b)].sort((x, y) => y - x)
      return (light + 0.05) / (dark + 0.05)
    }
    const opaque = (colour) => {
      paint.clearRect(0, 0, 1, 1)
      paint.fillStyle = colour
      paint.fillRect(0, 0, 1, 1)
      return paint.getImageData(0, 0, 1, 1).data[3] === 255
    }
    const backdrop = (element) => {
      for (let at = element; at !== null; at = at.parentElement) {
        const fill = getComputedStyle(at).backgroundColor
        if (opaque(fill)) {
          return fill
        }
      }
      return "#ffffff"
    }
    const rows = [...document.querySelectorAll(".row .text")].filter((text) => text.querySelector(".irc") !== null)
    const spans = rows.flatMap((text) => [...text.querySelectorAll(".irc[data-fg]")])
    const worst = spans
      .map((span) => ({
        text: span.textContent,
        raw: span.style.getPropertyValue("--irc-fg"),
        ratio: contrast(getComputedStyle(span).color, backdrop(span)),
        rawRatio: contrast(span.style.getPropertyValue("--irc-fg"), backdrop(span)),
      }))
      .sort((a, b) => a.ratio - b.ratio)[0]
    const fills = rows
      .flatMap((text) => [...text.querySelectorAll(".irc[data-bg]")])
      .map((span) => {
        const style = getComputedStyle(span)
        const [l, c] = (style.backgroundColor.match(/oklch\(([\d.]+) ([\d.]+)/) ?? []).slice(1).map(Number)
        return { text: span.textContent.slice(0, 24), raw: span.style.getPropertyValue("--irc-bg"), fill: style.backgroundColor, l, c, ratio: contrast(style.color, style.backgroundColor) }
      })
    const link = rows.map((text) => text.querySelector("a[href^='https://releases.test/']")).find((found) => found !== null)
    const lead = rows.flatMap((text) => [...text.querySelectorAll(".irc[data-bold]")]).find((span) => span.textContent === "New release:")
    return {
      rows: rows.length,
      controls: rows.filter((text) => /\p{Cc}/u.test(text.textContent)).length,
      worst,
      fills,
      darkest: Math.min(...spans.map((span) => contrast(span.style.getPropertyValue("--irc-fg"), backdrop(span)))),
      link: link === undefined ? null : { href: link.getAttribute("href"), text: link.textContent, coloured: link.querySelector(".irc[data-fg]") !== null },
      lead: lead === undefined || lead === null ? null : { text: lead.textContent, weight: getComputedStyle(lead).fontWeight },
    }
  })

for (const scheme of ["dark", "light"]) {
  await page.emulateMedia({ colorScheme: scheme })
  await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))))
  const seen = await facts()
  if (scheme === "dark") {
    check(seen.rows > 0 && seen.controls === 0, "announce lines show their words with no stray formatting codes", JSON.stringify({ rows: seen.rows, controls: seen.controls }))
    check(seen.lead?.text === "New release:" && Number(seen.lead.weight) >= 700, "bold text from the bot is bold", JSON.stringify(seen.lead))
    check(seen.link?.coloured === true && seen.link.href === seen.link.text, "a coloured link still opens the whole address", JSON.stringify(seen.link))
    check(seen.darkest < 3, "the bot sends colours that would be hard to read on this theme as they are", seen.darkest.toFixed(2))
  }
  const loudest = seen.fills.toSorted((a, b) => (b.c ?? 9) - (a.c ?? 9))[0]
  const faintest = seen.fills.toSorted((a, b) => a.ratio - b.ratio)[0]
  const toned = seen.fills.every((fill) => fill.c <= 0.09 && (scheme === "dark" ? fill.l <= 0.33 : fill.l >= 0.87))
  check(seen.fills.length > 0 && toned, `background colours from the bot sit quietly in the ${scheme} theme`, JSON.stringify(loudest))
  check(seen.fills.length > 0 && faintest.ratio >= 4.5, `text on a background colour reads clearly on the ${scheme} theme`, JSON.stringify({ ...faintest, ratio: faintest?.ratio.toFixed(2) }))
  check(
    seen.worst.ratio >= 4.5,
    `every colour from the bot reads clearly on the ${scheme} theme`,
    JSON.stringify({ ...seen.worst, ratio: seen.worst.ratio.toFixed(2), rawRatio: seen.worst.rawRatio.toFixed(2) }),
  )
  if (shots !== null) {
    await page.locator(".app").screenshot({ path: `${shots}/colours-${scheme}.png` })
  }
}

const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR"))
check(real.length === 0, "no console errors", real.join(" | "))
await browser.close()
console.log(failures.length === 0 ? "colour check passed" : `colour check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
