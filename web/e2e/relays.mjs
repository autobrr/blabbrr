import { openPage } from "./browser.mjs"

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const bridge = "SiteBridge"
const { browser, page, problems } = await openPage({ width: 1440, height: 900 })
await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
const menu = page.locator("[data-slot='context-menu-content'][data-state='open']")
const items = async () => (await menu.getByRole("menuitem").allTextContents()).map((text) => text.trim())
const bridgeLines = () =>
  page.evaluate(
    (bridge) =>
      [...document.querySelectorAll(".row[data-kind='message']")]
        .map((row) => ({
          id: row.getAttribute("data-row"),
          nick: (() => {
            const name = row.querySelector(".nick")?.cloneNode(true)
            name?.querySelectorAll(".via, .role").forEach((part) => part.remove())
            return name?.textContent?.trim() ?? ""
          })(),
          via: row.querySelector(".nick .via")?.textContent ?? "",
          text: row.querySelector(".text")?.textContent ?? "",
        }))
        .filter((line) => line.via === `via ${bridge}` || line.nick === bridge),
    bridge,
  )
const until = async (test, limit) => {
  const end = Date.now() + limit
  while (Date.now() < end) {
    const value = await test()
    if (value) {
      return value
    }
    await page.waitForTimeout(100)
  }
  return null
}
const choose = async (nick, label) => {
  const row = page.locator(".row[data-lead]", { has: page.locator(".nick", { hasText: nick }) }).last()
  await row.locator(".nick").click({ button: "right" })
  await menu.waitFor()
  const offered = await items()
  if (offered.includes(label)) {
    await menu.getByRole("menuitem", { name: label }).click()
  } else {
    await page.keyboard.press("Escape")
  }
  await menu.waitFor({ state: "detached" })
  return offered
}

const first = await until(async () => {
  const lines = await bridgeLines()
  return lines.length > 0 ? lines : null
}, 120_000)
check(first !== null, "the demo bridge speaks in #lounge", JSON.stringify(first?.slice(-1)))
const raw = async () => {
  const lines = await bridgeLines()
  return lines.length > 0 && lines.every((line) => line.nick === bridge && line.via === "") ? lines : null
}
if (first?.some((line) => line.via !== "") === true) {
  await choose(first.find((line) => line.via !== "").nick, `${bridge} is not a relay`)
}
const plain = await until(raw, 10_000)
check(plain !== null, "before it counts as a relay, the bridge's lines are its own, names and all", JSON.stringify((await bridgeLines()).slice(-2)))
const named = new Map((plain ?? []).map((line) => [line.id, /^\[([^\]\s]+)\] /.exec(line.text)?.[1]]))
check(JSON.stringify(await choose(bridge, `Treat ${bridge} as a relay`)) === JSON.stringify(["Mention", "Message", "Search messages", `Treat ${bridge} as a relay`]), "right-clicking the bridge offers to treat it as a relay")
const marked = await page.evaluate(() => {
  const rows = [...document.querySelectorAll(".row[data-row]")]
  for (const row of rows) {
    row.dataset.probe = "kept"
  }
  return rows.map((row) => row.dataset.row)
})
const relayed = await until(async () => {
  const lines = await bridgeLines()
  return lines.length > 0 && lines.every((line) => line.via === `via ${bridge}`) ? lines : null
}, 10_000)
check(relayed !== null, "every bridge line shows under a name it relays, marked as via the bridge", JSON.stringify((relayed ?? (await bridgeLines())).slice(-3)))
const wrong = (relayed ?? []).filter((line) => named.has(line.id) && named.get(line.id) !== line.nick)
check(relayed !== null && wrong.length === 0, "each relayed line shows under the name that was in its brackets, also when it answers someone", JSON.stringify(wrong.slice(0, 3)))
check(relayed !== null && relayed.every((line) => !line.text.startsWith("[")), "the name in brackets is gone from the relayed words", JSON.stringify(relayed?.slice(-2)))
const kept = await page.evaluate((marked) => [...document.querySelectorAll(".row[data-row]")].filter((row) => marked.includes(row.dataset.row) && row.dataset.probe !== "kept").length, marked)
check(kept === 0, "the lines change in place, without reloading the channel", `${kept} rows were rebuilt`)
const headerFit = await page.evaluate(() => {
  const via = [...document.querySelectorAll(".row[data-lead] .nick .via")].at(-1)
  const row = via?.closest(".row")
  const time = row?.querySelector("time")
  if (via === undefined || time === null || time === undefined) {
    return null
  }
  return {
    sameLine: Math.abs(via.getBoundingClientRect().top - time.getBoundingClientRect().top) < 6,
    smaller: parseFloat(getComputedStyle(via).fontSize) < parseFloat(getComputedStyle(via.parentElement).fontSize),
  }
})
check(headerFit?.sameLine === true && headerFit.smaller, "the via label sits in the row's header beside the time, smaller than the name", JSON.stringify(headerFit))

if (relayed !== null) {
  const offered = await choose(relayed.at(-1).nick, `${bridge} is not a relay`)
  check(JSON.stringify(offered) === JSON.stringify([`${bridge} is not a relay`]), "right-clicking a relayed name offers to undo the relay", JSON.stringify(offered))
  check((await until(raw, 10_000)) !== null, "after the undo, the lines are the bridge's own again, names and all", JSON.stringify((await bridgeLines()).slice(-2)))
  await choose(bridge, `Treat ${bridge} as a relay`)
  check((await until(async () => ((await bridgeLines()).every((line) => line.via === `via ${bridge}`) ? true : null), 10_000)) === true, "treating it as a relay again brings the names back")
}

const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(real.length === 0, "the console stays clean", real.join(" | "))
await browser.close()
if (failures.length > 0) {
  console.log(`${failures.length} relay checks failed`)
  process.exit(1)
}
console.log("relays check passed")
