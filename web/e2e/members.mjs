import { nickHue } from "../src/ui/kit/format.ts"
import { openPage } from "./browser.mjs"
import { ircVisitor } from "./visitor.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const fling = (target) =>
  target.evaluate(async () => {
    const scroller = document.querySelector(":is([data-panel='members'], [data-pane='end']) .members")
    const list = scroller.querySelector(".members-list")
    const frame = () => new Promise((done) => requestAnimationFrame(done))
    const uncovered = () => {
      const view = scroller.getBoundingClientRect()
      const whole = list.getBoundingClientRect()
      const top = Math.max(view.top, whole.top)
      const bottom = Math.min(view.bottom, whole.bottom - 12)
      const spans = [...list.querySelectorAll(".members-row")].map((row) => row.getBoundingClientRect()).sort((a, b) => a.top - b.top)
      let reached = top
      let gap = 0
      for (const span of spans) {
        if (span.top > reached) {
          gap += Math.min(span.top, bottom) - reached
        }
        reached = Math.max(reached, span.bottom)
        if (reached >= bottom) {
          break
        }
      }
      return gap + Math.max(0, bottom - reached)
    }
    scroller.scrollTop = 0
    await frame()
    await frame()
    let worst = 0
    let frames = 0
    for (; frames < 600 && scroller.scrollTop + scroller.clientHeight < scroller.scrollHeight - 1; frames++) {
      await frame()
      scroller.scrollTop += 200
      worst = Math.max(worst, uncovered())
    }
    for (let back = 0; back < 600 && scroller.scrollTop > 0; back++, frames++) {
      await frame()
      scroller.scrollTop -= 200
      worst = Math.max(worst, uncovered())
    }
    const skipping = [scroller, list, ...list.querySelectorAll(".members-row, .member")].filter((element) => getComputedStyle(element).contentVisibility !== "visible").length
    return { worst: Math.round(worst), frames, most: list.querySelectorAll(".members-row").length, skipping }
  })

const visitor = `visitor${Math.floor(Math.random() * 9000) + 1000}`

const { browser, page, problems } = await openPage({ width: 1000, height: 800 })

await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
const truth = await page.evaluate(async () => {
  const buffer = Number(localStorage.getItem("snug.lastRoom"))
  return (await (await fetch(`/api/buffers/${buffer}/members`)).json()).members
})
const people = page.locator(".head-people")
await page.waitForFunction((count) => document.querySelector(".head-people")?.textContent === String(count), truth.length, { timeout: 10_000 }).catch(() => {})
check((await people.textContent()) === String(truth.length), "the header counts the people in the channel", `${await people.textContent()} shown, ${truth.length} in the channel`)
check((await people.getAttribute("aria-label")) === `Show the ${truth.length} people in #lounge`, "the people button says what it opens and how many", await people.getAttribute("aria-label"))

await people.click()
const panel = page.locator("[data-panel='members']")
await panel.waitFor()
const sweep = () =>
  page.evaluate(async () => {
    const scroller = document.querySelector(":is([data-panel='members'], [data-pane='end']) .members")
    const frame = () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)))
    const rows = new Map()
    scroller.scrollTop = 0
    for (let steps = 0; steps < 500; steps++) {
      await frame()
      for (const row of scroller.querySelectorAll(".members-row")) {
        const top = Number.parseFloat(row.style.transform.slice("translateY(".length))
        rows.set(
          top,
          row.matches("h3")
            ? { heading: row.firstChild?.textContent ?? "" }
            : { symbol: row.querySelector(".role [aria-hidden]")?.textContent ?? "", nick: row.querySelector(".member-nick")?.textContent ?? "" },
        )
      }
      if (scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 1) {
        break
      }
      scroller.scrollTop += scroller.clientHeight
    }
    scroller.scrollTop = 0
    await frame()
    return [...rows.entries()].sort(([a], [b]) => a - b).map(([, row]) => row)
  })
const groups = async () =>
  (await sweep()).reduce((found, row) => {
    if ("heading" in row) {
      found.push({ title: row.heading, members: [] })
    } else {
      found.at(-1)?.members.push(row)
    }
    return found
  }, [])
const listedNick = async (nick) => (await groups()).some((group) => group.members.some((member) => member.nick === nick))
const until = async (test, timeout) => {
  for (const start = Date.now(); Date.now() - start < timeout; await page.waitForTimeout(250)) {
    if (await test()) {
      return true
    }
  }
  return false
}
const roleOrder = [
  ["owner", "Owners", "~"],
  ["admin", "Admins", "&"],
  ["op", "Operators", "@"],
  ["halfop", "Half-operators", "%"],
  ["voice", "Voiced", "+"],
]
const listed = async () => {
  const live = await page.evaluate(async () => (await (await fetch(`/api/buffers/${Number(localStorage.getItem("snug.lastRoom"))}/members`)).json()).members)
  return { live, seen: await groups() }
}
let { live, seen } = await listed()
for (let tries = 0; tries < 5 && seen.reduce((total, group) => total + group.members.length, 0) !== live.length; tries++) {
  await page.waitForTimeout(400)
  ;({ live, seen } = await listed())
}
const ranked = roleOrder.filter(([role]) => live.some((member) => member.role === role))
const wantTitles = [...ranked.map(([, title]) => title), ...(live.some((member) => member.role === undefined) ? [ranked.length === 0 ? "Members" : "Everyone else"] : [])]
const titles = seen.map((group) => group.title)
check(ranked.length >= 3 && JSON.stringify(titles) === JSON.stringify(wantTitles), "people are grouped by role from the owner down", JSON.stringify({ titles, wantTitles }))
const wrongSymbol = live.filter((member) => {
  const [, title, symbol] = roleOrder.find(([role]) => role === member.role) ?? [undefined, ranked.length === 0 ? "Members" : "Everyone else", ""]
  return seen.find((group) => group.title === title)?.members.find((row) => row.nick === member.nick)?.symbol !== symbol
})
check(wrongSymbol.length === 0, "each person is in their role's group with its symbol: ~ owner, & admin, @ operator, % half-operator, + voiced", JSON.stringify(wrongSymbol.slice(0, 3)))
check(seen.reduce((total, group) => total + group.members.length, 0) === live.length, "every member is listed once")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/members-desktop.png` })
}

const guest = ircVisitor(visitor)
await guest.ready
guest.send("JOIN #lounge")
const joined = await until(() => listedNick(visitor), 10_000)
check(joined, "someone who joins shows up in the open list without a reload")
const counted = await page
  .waitForFunction((count) => document.querySelector(".head-people")?.textContent === String(count), truth.length + 1, { timeout: 5_000 })
  .then(
    () => true,
    () => false,
  )
check(counted, "the header count goes up when someone joins")

const myNick = () =>
  page.evaluate(async () => {
    const stop = new AbortController()
    const reader = (await fetch("/api/events", { signal: stop.signal })).body.getReader()
    const decoder = new TextDecoder()
    let text = ""
    while (!text.includes("\n\n")) {
      const { value, done } = await reader.read()
      if (done) {
        break
      }
      text += decoder.decode(value, { stream: true })
    }
    stop.abort()
    const data = text
      .split("\n\n")[0]
      .split("\n")
      .filter((line) => line.startsWith("data:"))
      .map((line) => line.slice(5))
      .join("")
    return JSON.parse(data).networks?.[0]?.nick ?? ""
  })
const settled = await until(async () => (await myNick()) === "silt", 20_000)
check(settled, "the demo has given you back the nick silt")
const tag = `colour${Math.floor(Math.random() * 9000) + 1000}`
const newcomerNick = [..."bcdefghijklmnop"].map((suffix) => `${visitor}${suffix}`).find((nick) => nickHue(nick) !== nickHue(visitor))
const beforeMembers = async (run) => {
  const release = Promise.withResolvers()
  const path = "**/api/buffers/*/members"
  const hold = async (route) => {
    await release.promise
    await route.continue()
  }
  await page.route(path, hold)
  try {
    await run()
  } finally {
    release.resolve()
    await page.unrouteAll({ behavior: "wait" })
  }
}
const newcomer = ircVisitor(newcomerNick)
await newcomer.ready
await beforeMembers(async () => {
  newcomer.send("JOIN #lounge")
  newcomer.send(`PRIVMSG #lounge :arrived as [${newcomerNick}]`)
  const greeting = page.locator(".row .text").filter({ hasText: `arrived as [${newcomerNick}]` })
  const name = await greeting.evaluate((row) => row.querySelector(".nick-ref")?.textContent)
  check(name === newcomerNick, "a new name has color before the next member list arrives")
  if (shots !== null) await greeting.screenshot({ path: `${shots}/members-live-name.png` })
})
await until(() => listedNick(newcomerNick), 10_000)
guest.send(`PRIVMSG #lounge :${tag} ${visitor.toUpperCase()}, [${newcomerNick}] and ${visitor}s say hi to nobody_here and silt`)
const named = () =>
  page.evaluate((tag) => {
    const row = [...document.querySelectorAll(".row")].find((found) => found.querySelector(".text")?.textContent?.includes(tag))
    return row === undefined ? null : [...row.querySelectorAll(".nick-ref")].map((ref) => ({ text: ref.textContent, colour: getComputedStyle(ref).color, self: ref.dataset.self !== undefined }))
  }, tag)
await until(async () => (await named())?.length === 3, 10_000)
const refs = (await named()) ?? []
const listColour = async (nick) => {
  await panel.locator("input[role='searchbox']").fill(nick)
  const row = panel.locator(".member-nick").getByText(nick, { exact: true })
  const colour = await row.evaluate((found) => getComputedStyle(found).color, undefined, { timeout: 5_000 }).catch(() => null)
  await panel.locator("input[role='searchbox']").fill("")
  return colour
}
const listColours = {
  [visitor]: await listColour(visitor),
  [newcomerNick]: await listColour(newcomerNick),
  plain: await page.evaluate(() => {
    const probe = document.createElement("span")
    probe.style.color = "var(--foreground)"
    document.body.append(probe)
    const plain = getComputedStyle(probe).color
    probe.remove()
    return plain
  }),
}
check(
  JSON.stringify(refs.map((ref) => ref.text)) === JSON.stringify([visitor.toUpperCase(), newcomerNick, "silt"]),
  "names of people in the channel are picked out of a message, in any case and inside brackets, and other words are not",
  JSON.stringify(refs.map((ref) => ref.text)),
)
const wrongColour = refs.filter((ref) => !ref.self && (listColours[ref.text === visitor.toUpperCase() ? visitor : ref.text] ?? "missing") !== ref.colour)
check(
  refs.length === 3 && wrongColour.length === 0 && listColours[visitor] !== listColours[newcomerNick],
  "a name in a message has the same colour as that person in the member list",
  JSON.stringify({ wrongColour, listColours }),
)
const own = refs.find((ref) => ref.text === "silt")
check(own?.self === true && own.colour === listColours.plain, "your own name in a message has the colour of your own nick", JSON.stringify(own))
const search = panel.locator("input[role='searchbox']")
await search.fill("silt")
const you = panel.locator(".member[data-self]")
await you.waitFor({ timeout: 5_000 })
const yours = await you.evaluate((row) => {
  let strength = 1
  for (let node = row; node !== null; node = node.parentElement) {
    strength *= Number(getComputedStyle(node).opacity)
  }
  return { strength, tag: row.tagName, label: row.querySelector(".member-you")?.textContent ?? "" }
})
await search.fill("")
check(yours.strength === 1 && yours.tag !== "BUTTON" && yours.label === "you", "your own name in the list is drawn at full strength, marked you, and is not a greyed-out button", JSON.stringify(yours))
const plainNick = truth.find((member) => member.role === undefined && member.nick !== "silt")?.nick ?? ""
await search.fill(plainNick)
await until(() => panel.evaluate((list, nick) => [...list.querySelectorAll(".member")].some((member) => member.textContent?.includes(nick)), plainNick), 5_000)
const lined = await panel.evaluate((list) => {
  const textStart = (element) => {
    const text = document.createTreeWalker(element, NodeFilter.SHOW_TEXT).nextNode()
    if (text === null) {
      return null
    }
    const range = document.createRange()
    range.selectNodeContents(text)
    return Math.round(range.getBoundingClientRect().left)
  }
  const heading = list.querySelector(".members-heading")
  const plain = [...list.querySelectorAll(".member")].find((member) => member.querySelector(".role") === null)
  return { heading: heading === null ? null : textStart(heading), plain: plain === undefined ? null : textStart(plain) }
})
check(lined.heading !== null && lined.plain === lined.heading, "a person without a role lines up with the group titles, with no gap held for a symbol", JSON.stringify(lined))
await search.fill("")
await beforeMembers(async () => {
  const renamed = `${newcomerNick}x`
  newcomer.send(`NICK ${renamed}`)
  newcomer.send(`PRIVMSG #lounge :updated from ${newcomerNick} to ${renamed}`)
  const line = page.locator(".row .text").filter({ hasText: `updated from ${newcomerNick}` })
  const names = await line.evaluate((row) => [...row.querySelectorAll(".nick-ref")].map((ref) => ref.textContent))
  check(names.length === 1 && names[0] === renamed, "a rename replaces the old name before the next member list arrives")
  check(!((await named()) ?? []).some((ref) => ref.text === newcomerNick), "earlier messages stop highlighting the old name")
  newcomer.close()
  const faded = await until(async () => (await line.locator(".nick-ref").count()) === 0, 5_000)
  check(faded, "a name stops being coloured when that person leaves the channel")
})
guest.close()
const left = await until(async () => !(await listedNick(visitor)), 10_000)
check(left, "someone who quits leaves the open list without a reload")

const finder = panel.locator("input[role='searchbox']")
if (truth.length > 12) {
  await finder.fill("ZE")
  const matching = truth
    .filter((member) => member.nick.toLowerCase().includes("ze"))
    .map((member) => member.nick)
    .sort()
  await page.waitForFunction((count) => document.querySelector(".members-total")?.textContent?.startsWith(`${count} of`), matching.length, { timeout: 5_000 }).catch(() => {})
  const found = (await groups()).flatMap((group) => group.members.map((member) => member.nick)).sort()
  const now = await page.evaluate(async () => (await (await fetch(`/api/buffers/${Number(localStorage.getItem("snug.lastRoom"))}/members`)).json()).members.map((member) => member.nick))
  const kept = matching.filter((nick) => now.includes(nick))
  const fits = found.every((nick) => nick.toLowerCase().includes("ze") && (matching.includes(nick) || now.includes(nick)))
  check(kept.every((nick) => found.includes(nick)) && fits && found.includes("zeph"), "finding someone matches any part of the name in any case", JSON.stringify({ found, kept }))
  await finder.fill("")
} else {
  check((await finder.count()) === 0, "a short list has no find field")
}

await finder.fill("zeph")
await panel.locator(".member", { hasText: "zeph" }).click()
await panel.waitFor({ state: "detached" })
const draft = await page.locator(".composer textarea").inputValue()
check(draft === "zeph: ", "tapping a person starts a message to them", JSON.stringify(draft))
const newest = await page.evaluate(() => Math.max(0, ...[...document.querySelectorAll(".row[data-row^='m']")].map((row) => Number(row.dataset.row.slice(1)))))
const composer = page.locator(".composer textarea")
await composer.press("End")
await composer.pressSequentially("are you here?")
await composer.press("Enter")
const reply = await page.waitForFunction((after) => {
  for (const row of document.querySelectorAll(".row[data-lead]")) {
    if (Number(row.dataset.row.slice(1)) <= after) continue
    const nick = row.querySelector(":scope > .nick")
    if (nick?.lastChild?.textContent !== "zeph") continue
    const role = nick.querySelector(".role")
    return { symbol: role?.querySelector("[aria-hidden]")?.textContent, title: role?.getAttribute("title") }
  }
  return null
}, newest, { timeout: 10_000 })
const marked = await reply.jsonValue()
check(marked.symbol === "@" && marked.title === "Operator", "a message from the operator shows their role before the nick", JSON.stringify(marked))
if (shots !== null) {
  await page.screenshot({ path: `${shots}/members-chat.png` })
}

const plainSpeaker = await page.evaluate(() => [...document.querySelectorAll(".row[data-lead] > .nick")].some((nick) => nick.querySelector(".role") === null))
check(plainSpeaker, "someone without a role has no mark")

await beforeMembers(async () => {
  await page.reload({ waitUntil: "domcontentloaded" })
  const greeting = page.locator(".row .text").filter({ hasText: "zeph: are you here?" }).last()
  const name = await greeting.evaluate((row) => row.querySelector(".nick-ref")?.textContent)
  check(name === "zeph", "history gives a name color before the first member list arrives")
  if (shots !== null) await greeting.screenshot({ path: `${shots}/members-history-name.png` })
})

await page.click(".room:has-text('#help')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
const roster = () => page.evaluate(async () => (await (await fetch(`/api/buffers/${Number(localStorage.getItem("snug.lastRoom"))}/members`)).json()).members.map((member) => member.nick))
const crowd = await roster()
await page.locator(".head-people").click()
await panel.waitFor()
await page.waitForFunction(() => document.querySelectorAll("[data-panel='members'] .member").length > 0)
const placed = await panel.locator(".members-row").count()
check(crowd.length >= 500 && placed < 100, "a big channel puts only the rows near the screen on the page", `${placed} rows for ${crowd.length} people`)
const flung = await fling(page)
check(flung.frames > 50 && flung.worst === 0, "a fast scroll through a big channel never shows an empty gap", JSON.stringify(flung))
check(flung.skipping === 0, "no row in the list skips painting, which showed black frames during a fast scroll", JSON.stringify(flung))
const everyone = (await groups()).flatMap((group) => group.members.map((member) => member.nick))
const later = await roster()
const stayed = crowd.filter((nick) => later.includes(nick))
const reached = new Set(everyone)
const missing = stayed.filter((nick) => !reached.has(nick))
const strangers = everyone.filter((nick) => !crowd.includes(nick) && !later.includes(nick))
check(
  stayed.length >= 500 && reached.size === everyone.length && missing.length === 0 && strangers.length === 0,
  "scrolling to the end reaches every person in a big channel once",
  `${everyone.length} listed, ${reached.size} different, ${stayed.length} there the whole time, missing ${missing.join(" ")}, not there ${strangers.join(" ")}`,
)
const farthest = everyone.at(-1) ?? ""
await finder.fill(farthest)
const foundFar = await panel
  .locator(".member-nick", { hasText: farthest })
  .first()
  .isVisible({ timeout: 5_000 })
  .catch(() => false)
check(farthest !== "" && foundFar, "finding someone at the end of a big list shows them at once", farthest)
await finder.fill("")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/members-crowd.png` })
}
await page.keyboard.press("Escape")
await panel.waitFor({ state: "detached" })

await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.click("[aria-label='Show networks and channels']")
await phone.page.click(".room:has-text('#lounge')")
await phone.page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
await phone.page.locator(".head-people").click()
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "end")
await phone.page.waitForFunction(() => Math.round(document.querySelector(".pane-side[data-pane='end']").getBoundingClientRect().right) === innerWidth, null, { timeout: 3_000 }).catch(() => {})
const side = await phone.page.locator(".pane-side[data-pane='end']").boundingBox()
check(side !== null && Math.round(side.x + side.width) === 390, "on a phone the list slides in from the right edge as its own pane", JSON.stringify(side))
const box = await phone.page.locator("[data-pane='end'] .member").first().boundingBox()
check(box !== null && box.height >= 44, "each person is at least 44 pixels tall on a touch screen", `${box?.height}px`)
if (shots !== null) {
  await phone.page.waitForTimeout(400)
  await phone.page.screenshot({ path: `${shots}/members-phone.png` })
}
await phone.page.keyboard.press("Escape")
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "chat")
await phone.page.click("[aria-label='Show networks and channels']")
await phone.page.click(".room:has-text('#help')")
await phone.page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
await phone.page.locator(".head-people").click()
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "end" && document.querySelectorAll("[data-pane='end'] .member").length > 0)
await phone.page.waitForTimeout(500)
const phoneFling = await fling(phone.page)
check(phoneFling.frames > 50 && phoneFling.worst === 0, "on a phone a fast scroll through a big channel never shows an empty gap", JSON.stringify(phoneFling))
if (shots !== null) {
  await phone.page.screenshot({ path: `${shots}/members-phone-crowd.png` })
}
await phone.browser.close()

const noise = [...problems, ...phone.problems].filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "no errors in the console", noise.join(" | "))

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("members check passed")
}
