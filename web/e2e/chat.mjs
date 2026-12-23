import { openPage, signIn, withMessageActions } from "./browser.mjs"

const shots = process.argv[2] ?? null
const { browser, context, page, problems } = await openPage()
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}
const shot = async (name, locator = page.locator(".app")) => {
  if (shots !== null) {
    await page.mouse.move(640, 5)
    await locator.screenshot({ path: `${shots}/${name}.png` })
  }
}
const frames = (count) =>
  page.evaluate(
    (wanted) =>
      new Promise((resolve) => {
        let left = wanted
        const tick = () => (--left <= 0 ? resolve() : requestAnimationFrame(tick))
        requestAnimationFrame(tick)
      }),
    count,
  )

await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
await frames(5)
const bufferId = await page.evaluate(() => Number(localStorage.getItem("snug.lastRoom")))
const newest = async () => (await page.evaluate(async (buffer) => (await fetch(`/api/buffers/${buffer}/messages?limit=1`)).json(), bufferId)).messages[0]

const direct = page.locator(".row[data-row^='m']:not([data-self])", {
  hasNot: page.locator(".nick", { hasText: "SiteBridge" }),
})
const pickedKey = await direct.nth(-14).getAttribute("data-row")
const targetRow = page.locator(`.row[data-row='${pickedKey}']`)
const targetNick = await targetRow.evaluate((row) => {
  const nick = row.querySelector(".nick").cloneNode(true)
  nick.querySelectorAll(".role, .via").forEach((part) => part.remove())
  return nick.textContent
})
const targetKey = await targetRow.getAttribute("data-row")
await withMessageActions(targetRow, (row) => row.locator("button[aria-label^='Reply to']").click())
const bar = page.locator(".reply-bar")
await bar.waitFor()
check((await bar.locator(".reply-bar-target strong").textContent()) === targetNick, "reply bar names the person being answered", targetNick)
await page.waitForFunction(() => document.querySelector(".reply-bar-plan code") !== null, null, { timeout: 3000 })
const planned = await bar.locator(".reply-bar-plan code").textContent()
check(planned.startsWith(`${targetNick}: re "`), "the preview shows the quote the channel will see for a far message", planned)
check(await page.evaluate(() => document.activeElement?.tagName === "TEXTAREA"), "focus moves to the message box")
await shot("reply-bar")

const sentAt = Date.now()
const said = `that worked for me too, thanks ${Date.now().toString(36)}`
await page.keyboard.type(said)
const typed = await page.evaluate(
  (said) =>
    new Promise((resolve, reject) => {
      const box = document.querySelector(".scroller")
      const seen = new MutationObserver(() => {
        const mine = [...box.querySelectorAll(".row[data-self]")].at(-1)
        if (mine?.textContent.includes(said)) {
          clearTimeout(deadline)
          seen.disconnect()
          resolve(performance.now() - started)
        }
      })
      const deadline = setTimeout(() => {
        seen.disconnect()
        reject(new Error("Enter did not add a sent message"))
      }, 5000)
      seen.observe(box, { childList: true, subtree: true })
      const started = performance.now()
      document.querySelector(".composer textarea").dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }))
    }),
  said,
)
check(typed < 50, "the sent line is on screen within a frame or two of Enter", `${typed.toFixed(1)} ms`)
await page.waitForFunction(
  (said) => {
    const mine = [...document.querySelectorAll(".row[data-self][data-row^='m']")].at(-1)
    return mine?.textContent.includes(said) === true
  },
  said,
  { timeout: 5000 },
)
const confirmed = Date.now() - sentAt
const mine = page.locator(".row[data-self][data-row^='m']").last()
check((await mine.locator(".text").textContent()) === said, "the sent line shows only what was typed", `confirmed after ${confirmed} ms`)
const contextNick = await mine
  .locator(".reply-context .reply-nick")
  .textContent({ timeout: 3000 })
  .catch(() => null)
check(contextNick === targetNick, "the sent line carries the context of what it answers", `${contextNick} vs ${targetNick}`)
const wire = await page.evaluate(
  async ({ buffer, said }) => {
    const recent = await (await fetch(`/api/buffers/${buffer}/messages?limit=30`)).json()
    return recent.messages.findLast((message) => message.self === true && message.text.endsWith(said))
  },
  { buffer: bufferId, said },
)
check(wire.text.startsWith(`${targetNick}: re "`) && wire.text.endsWith(` - ${said}`), "IRC got a plain line with nick and quote", wire.text)
check(wire.reply?.to === Number(targetKey.slice(1)) && wire.reply?.certainty === "explicit", "the server linked the reply to the exact message")
check(!(await bar.isVisible()) && (await page.inputValue(".composer textarea")) === "", "the reply bar and the box clear after sending")
await shot("reply-sent")

await mine.locator("button.reply-context").click()
await page.waitForSelector(`.row[data-row="${targetKey}"][data-flash]`, { timeout: 3000 })
check(await page.locator(`.row[data-row="${targetKey}"]`).isVisible(), "clicking the context jumps to the original and marks it")
const landing = await page.evaluate((key) => {
  const [mark] = document.querySelector(`.row[data-row="${key}"]`).getAnimations()
  const steps = mark?.effect.getKeyframes() ?? []
  const still = steps.filter((step) => step.backgroundColor === steps[0].backgroundColor)
  return { holdMs: Math.round((still.at(-1)?.computedOffset ?? 0) * (mark?.effect.getComputedTiming().duration ?? 0)), steps: steps.length }
}, targetKey)
check(landing.steps >= 3 && landing.holdMs >= 80 && landing.holdMs <= 250, "the mark on the landed line holds still for a beat before it fades", `${landing.holdMs} ms`)

await page.click(".pill-bottom").catch(() => undefined)
await frames(5)

await page.keyboard.press("Control+k")
await page.waitForSelector("[data-panel='palette'] [cmdk-item]")
check(await page.evaluate(() => document.activeElement?.hasAttribute("cmdk-input")), "Ctrl K opens the jump list with the cursor in the box")
await page.keyboard.type("hel")
await frames(3)
const offered = await page.locator("[data-panel='palette'] [cmdk-item][data-selected='true']").textContent()
check(offered.includes("#help"), "typing part of a channel name offers that channel first", offered)
await shot("palette", page.locator("[data-panel='palette']"))
await page.keyboard.press("Enter")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help" && document.querySelector("[data-panel='palette']") === null, null, { timeout: 5000 })
check(await page.evaluate(() => document.activeElement?.tagName === "TEXTAREA"), "Enter jumps to that channel, closes the list and puts the cursor in the message box")
await page.keyboard.press("Control+k")
await page.waitForSelector("[data-panel='palette'] [cmdk-item]")
await page.keyboard.type("zzzz nothing")
await frames(3)
const fallback = await page.locator("[data-panel='palette'] [cmdk-item][data-selected='true']").textContent()
check(fallback.includes('Search history for "zzzz nothing"'), "text that names no channel offers to search history for it", fallback)
await page.keyboard.press("Escape")
await page.waitForFunction(() => document.querySelector("[data-panel='palette']") === null)
await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
await frames(5)

await page.keyboard.press("Control+f")
await page.waitForSelector("[data-panel='search']")
check(await page.evaluate(() => document.activeElement?.classList.contains("search-input")), "Ctrl F opens search with the cursor in the box")
await shot("search-tips", page.locator("[data-panel='search']"))
const author = await page.evaluate(async () => (await (await fetch("/api/search?q=hardlinks&limit=20")).json()).hits.find((hit) => hit.nick !== "SiteBridge").nick)
const started = Date.now()
await page.keyboard.type(`hardlinks from:${author}`)
await page.waitForSelector(".hit", { timeout: 5000 })
const firstPaint = Date.now() - started
await page.waitForFunction(() => document.querySelector(".search-scope")?.hasAttribute("data-busy") === false)
const hits = await page.locator(".hit").count()
const allFrom = await page.locator(".hit .hit-nick").evaluateAll((nicks, author) => nicks.every((nick) => nick.textContent === author), author)
const marked = await page.locator(".hit mark").first().textContent()
check(hits > 0 && allFrom, "search finds lines by a word and a nick", `${hits} hits, first on screen ${firstPaint} ms after the first keystroke`)
check(marked.toLowerCase() === "hardlinks", "the matched word is marked in each result", marked)
check((await page.locator(".chip").allTextContents()).includes(`from ${author}`), "the filter that was understood is shown back")
await shot("search-results", page.locator("[data-panel='search']"))

await page.getByRole("searchbox", { name: "Search history", exact: true }).fill("hardlinks before:300d")
await page.waitForFunction(() => document.querySelector(".chip")?.textContent.startsWith("before") === true, null, { timeout: 5000 })
await page.waitForFunction(() => document.querySelector(".search-scope")?.hasAttribute("data-busy") === false)
const older = page.getByRole("button", { name: "Search older messages" })
if (await older.isVisible()) await older.click()
const oldHit = page.locator('.hit[aria-disabled="false"]').first()
const oldId = Number((await oldHit.getAttribute("id")).split("-").at(-1))
const oldTime = await oldHit.locator("time").getAttribute("datetime")
const oldWord = await oldHit.locator("mark").first().textContent()
check(oldWord.toLowerCase() === "hardlinks" && Date.parse(oldTime) < Date.now() - 300 * 86_400_000, "the search finds a matching message older than 300 days", oldTime)
await page.keyboard.press("Enter")
await page.waitForSelector(`.row[data-row="m${oldId}"][data-flash]`, { timeout: 5000 })
const landed = await page.evaluate((id) => {
  const box = document.querySelector(".scroller").getBoundingClientRect()
  const row = document.querySelector(`[data-row="m${id}"]`).getBoundingClientRect()
  return { inView: row.top >= box.top && row.bottom <= box.bottom, open: document.querySelector("[data-panel='search'][data-state='open']") !== null }
}, oldId)
check(landed.inView && !landed.open, "Enter on a result closes search and lands on that message in old history", `message ${oldId}`)
await shot("jumped")
check(await page.locator(".pill-bottom").isVisible(), "a way back to the present shows after the jump")
await page.click(".pill-bottom")
await page.waitForFunction(() => document.querySelector(".scroller").scrollTop === 0, null, { timeout: 5000 })

await page.keyboard.press("Control+f")
await page.waitForSelector("[data-panel='search']")
await page.keyboard.type("-freeleech")
await page.waitForSelector(".search-message")
check((await page.locator(".search-message").textContent()).includes("Add a word"), "a query with nothing to look for says so and returns nothing", await page.locator(".search-message").textContent())
await page.keyboard.press("Escape")
await page.waitForFunction(() => document.querySelector("[data-panel='search']") === null)
check(await page.evaluate(() => document.activeElement?.tagName === "TEXTAREA" || document.activeElement === document.body), "Escape closes search")

await page.fill(".composer textarea", "/motd irc.example")
await page.keyboard.press("Enter")
await page.getByText("Check the server buffer for replies.", { exact: true }).waitFor()
await page.waitForFunction(() => document.querySelector(".composer textarea")?.value === "")
check((await page.locator(".row[data-pending]").count()) === 0, "a forwarded command leaves no pending chat message")
await page.locator(".sidebar .network-menu").first().click()
await page.getByRole("menuitem", { name: "Open server messages" }).click()
await page.locator(".row").filter({ hasText: "Welcome to Simnet" }).last().waitFor()
check(await page.locator(".row").filter({ hasText: "Welcome to Simnet" }).count() === 1, "the server returns one message of the day")
await page.fill(".composer textarea", "/xTest   Target :  private example  ")
await page.keyboard.press("Enter")
await page.locator(".row .body").filter({ hasText: /^XTEST: Unknown command$/ }).last().waitFor()
check((await page.locator(".row").filter({ hasText: "private example" }).count()) === 0, "the server’s unknown command reply omits the submitted arguments")
await page.waitForFunction(() => document.querySelector(".composer textarea")?.value === "")
await page.keyboard.press("ArrowUp")
check((await page.inputValue(".composer textarea")) === "", "a forwarded command stays out of recall")
await shot("server-replies", page.locator(".stage"))
await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
await page.fill(".composer textarea", "/join")
await page.keyboard.press("Enter")
await page.waitForSelector(".composer-refusal", { timeout: 5000 })
const refusal = await page.locator(".composer-refusal").textContent()
check(refusal === "write /join and a channel", "an invalid built-in still gives its own hint", refusal)
await shot("send-failed", page.locator(".stage"))
check(
  (await page.inputValue(".composer textarea")) === "/join" && (await page.locator(".row[data-pending]").count()) === 0,
  "the refused command stays in the box and never shows as a sent line",
)
await page.fill(".composer textarea", "")

await context.setOffline(true)
const offlineText = `sent while offline ${Date.now()}`
await page.fill(".composer textarea", offlineText)
await page.keyboard.press("Enter")
await page.waitForSelector(".row[data-pending='waiting']", { timeout: 20_000 })
check(true, "a line sent while offline waits instead of failing")
await page.waitForSelector(".banner", { timeout: 60_000 })
check(true, "a banner says the connection dropped")
await shot("offline", page.locator(".stage"))
const before = (await newest().catch(() => null))?.id ?? 0
await context.setOffline(false)
await page.waitForFunction(() => document.querySelector(".row[data-pending]") === null, null, { timeout: 40_000 })
await page.waitForFunction(() => document.querySelector(".banner") === null, null, { timeout: 40_000 })
const after = await newest()
const copies = await page.evaluate(
  async ([buffer, text]) => {
    const recent = await (await fetch(`/api/buffers/${buffer}/messages?limit=200`)).json()
    return recent.messages.filter((message) => message.text === text).length
  },
  [bufferId, offlineText],
)
check(copies === 1 && after.id > before, "the waiting line goes out once when the connection returns", `${copies} copy on the server`)

const anchorBefore = await page.evaluate(() => {
  const box = document.querySelector(".scroller")
  box.scrollTop -= 3000
  return new Promise((resolve) =>
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        const top = box.getBoundingClientRect().top
        const row = [...box.querySelectorAll("[data-row^='m']")].find((entry) => entry.getBoundingClientRect().bottom > top + 1)
        resolve({ key: row.dataset.row, top: row.getBoundingClientRect().top - top })
      }),
    ),
  )
})
await page.click(".room:has-text('#help')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
await frames(4)
await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
await frames(4)
const anchorAfter = await page.evaluate((key) => {
  const box = document.querySelector(".scroller")
  const row = box.querySelector(`[data-row="${key}"]`)
  return row === null ? null : row.getBoundingClientRect().top - box.getBoundingClientRect().top
}, anchorBefore.key)
check(
  anchorAfter !== null && Math.abs(anchorAfter - anchorBefore.top) <= 1,
  "coming back to a channel returns to the line being read",
  `${anchorBefore.top.toFixed(1)} px then ${anchorAfter?.toFixed(1)} px`,
)

await page.click(".pill-bottom").catch(() => undefined)
await frames(5)
const box = page.locator(".composer textarea")
const picture = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==", "base64")
const stamp = Date.now().toString(36)
await box.fill(`the graph ${stamp}:`)
const chooser = page.waitForEvent("filechooser")
await page.getByRole("button", { name: "Attach a file" }).click()
await page.getByRole("button", { name: "Choose files" }).click()
await (await chooser).setFiles({ name: "My graph (1).png", mimeType: "image/png", buffer: picture })
await page.getByRole("button", { name: "Original file" }).click()
await page.getByRole("button", { name: "Allow uploads" }).click()
await page.getByRole("button", { name: "Original file" }).click()
await page.waitForFunction(() => /\/uploads\/[a-z2-7]{16}\/My-graph-1-\.png $/.test(document.querySelector(".composer textarea").value), null, { timeout: 10_000 })
const attached = await box.inputValue()
const link = attached.slice(`the graph ${stamp}: `.length).trim()
check(
  attached === `the graph ${stamp}: ${link} ` && link.startsWith(new URL("uploads/", page.url().split("?")[0]).href),
  "attaching a file puts a link to it on this server in the message box",
  attached,
)
check(await page.evaluate(() => document.activeElement?.tagName === "TEXTAREA"), "the cursor is back in the message box after the file is picked")
const stranger = await browser.newContext()
const served = await stranger.request.get(link)
const headers = served.headers()
check(
  served.status() === 200 && Buffer.compare(await served.body(), picture) === 0 && headers["content-type"] === "image/png" &&
    headers["content-disposition"] === "inline; filename=My-graph-1-.png" && headers["x-content-type-options"] === "nosniff",
  "someone who is not signed in gets the picture back under that link",
  `${served.status()} ${headers["content-type"]} ${headers["content-disposition"]}`,
)
const refused = await stranger.request.post(new URL("api/uploads?name=a.txt", page.url().split("?")[0]).href, { headers: { "X-Requested-With": "blabbrr" }, data: "words" })
check(refused.status() === 401, "someone who is not signed in cannot upload", `${refused.status()}`)
await stranger.close()

await page.keyboard.type("for @")
await page.locator(".mentions [role='option']").first().waitFor({ timeout: 8_000 })
await box.evaluate((node) => {
  const data = new DataTransfer()
  data.items.add(new File(["a few words\n"], "notes on it.txt", { type: "text/plain" }))
  node.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }))
})
await page.waitForFunction(() => /\/uploads\/[a-z2-7]{16}\/notes-on-it\.txt $/.test(document.querySelector(".composer textarea").value), null, { timeout: 10_000 })
await frames(5)
const both = await box.inputValue()
const pasted = both.trim().split(" ").at(-1)
check(both === `${attached}for @ ${pasted} `, "a pasted file lands as a second link where the cursor was", both)
check(
  (await page.locator(".mentions").count()) === 0 && (await box.evaluate((node) => node.selectionStart === node.value.length)),
  "the name list closes once the cursor has moved past the link",
)
const shared = both.trim()
const postedLinks = (a = link, b = pasted) => page.evaluate(
  async ([buffer, first, second]) => {
    const recent = await (await fetch(`/api/buffers/${buffer}/messages?limit=200`)).json()
    return recent.messages.filter(message => message.text.includes(first) || message.text.includes(second)).map(message => message.text)
  },
  [bufferId, a, b],
)
check((await postedLinks()).length === 0, "neither attachment reaches IRC before Send")
await page.keyboard.press("Enter")
await page.waitForFunction(
  (text) => [...document.querySelectorAll(".row[data-self][data-row^='m'] .text")].some((line) => line.textContent === text),
  shared,
  { timeout: 10_000 },
)
const posted = page.locator(".row[data-self][data-row^='m']").last()
check(
  (await posted.locator(`.text a[href="${link}"]`).count()) === 1 && (await posted.locator(`.text a[href="${pasted}"]`).count()) === 1 && (await box.inputValue()) === "",
  "the sent line shows both files as ordinary links and the box clears",
)
const onIrc = await postedLinks()
check(onIrc.length === 1 && onIrc[0] === shared, "IRC got one line with the two links", `${onIrc.length} on the server`)
await shot("upload-sent")

const phone = await browser.newContext({ viewport: { width: 390, height: 800 }, hasTouch: true, serviceWorkers: "block" })
await signIn(phone)
const touch = await phone.newPage()
const transfers = []
touch.on("request", request => {
  if (new URL(request.url()).pathname.endsWith("/api/uploads")) transfers.push(request)
})
await touch.addInitScript(() => {
  for (const method of ["getItem", "setItem"]) {
    const original = Storage.prototype[method]
    Storage.prototype[method] = function (key, ...args) {
      if (key.startsWith("blabbrr.upload.")) throw new DOMException("Blocked", "SecurityError")
      return original.call(this, key, ...args)
    }
  }
})
await touch.goto(new URL("?buffer=" + bufferId, page.url()).href)
const choose = async () => {
  const opening = touch.waitForEvent("filechooser")
  await touch.getByRole("button", { name: "Attach a file" }).tap()
  await touch.getByRole("button", { name: "Choose files" }).tap()
  await (await opening).setFiles({ name: "renamed.bin", mimeType: "application/octet-stream", buffer: picture })
  await touch.getByRole("button", { name: "Original file" }).tap()
  await touch.getByRole("button", { name: "Allow uploads" }).waitFor()
}
const cancel = touch.getByRole("alertdialog").getByRole("button", { name: "Cancel" })
await choose()
await cancel.tap()
await choose()
await touch.getByRole("button", { name: "Allow uploads" }).tap()
await touch.getByRole("button", { name: "Original file" }).waitFor()
await cancel.tap()
await choose()
await touch.getByRole("button", { name: "Allow uploads" }).tap()
await touch.getByRole("button", { name: "Original file" }).waitFor()
check(transfers.length === 0, "a second device with blocked storage asks every time and sends nothing on either cancellation")
await touch.getByRole("button", { name: "Original file" }).tap()
await touch.waitForFunction(() => document.querySelector(".composer textarea").value.includes("/renamed.bin"))
const renamed = (await touch.locator(".composer textarea").inputValue()).trim()
const downloaded = await phone.request.get(renamed)
check(transfers.length === 1 && downloaded.ok() && (await downloaded.body()).equals(picture), "touch approval uploads the renamed image unchanged exactly once")
check((await postedLinks(renamed, renamed)).length === 0, "approving an original by touch leaves the link out of IRC")
await phone.close()

await page.click(".add-network")
const setupPanel = page.locator("[data-panel='setup']")
await setupPanel.getByRole("combobox", { name: "Your tracker" }).waitFor()
await page.waitForFunction(() => document.querySelector("[data-panel='setup']")?.getAnimations().length === 0)
const folded = await page.evaluate(() => {
  const panel = document.querySelector("[data-panel='setup']").getBoundingClientRect()
  return {
    focused: document.activeElement?.hasAttribute("cmdk-input") ?? false,
    expanded: document.activeElement?.getAttribute("aria-expanded"),
    options: document.querySelectorAll("[role='option']").length,
    top: Math.round(panel.top),
    below: Math.round(innerHeight - panel.bottom),
    height: Math.round(panel.height),
  }
})
check(folded.focused && folded.expanded === "false" && folded.options === 0, "the tracker list starts folded away, with the cursor in its search box", JSON.stringify(folded))
check(folded.height < 360 && folded.top >= 32 && folded.below >= 32, "the dialog is only as tall as what it shows, with room around it", JSON.stringify(folded))
const trackers = page.getByRole("listbox", { name: "Your tracker" })
await page.keyboard.press("ArrowDown")
await trackers.waitFor()
const allPresets = await trackers.getByRole("option").count()
const fits = await trackers.evaluate((list) => {
  const box = list.closest("[data-slot='popover-content']").getBoundingClientRect()
  return { bottom: Math.round(innerHeight - box.bottom), height: Math.round(box.height), expanded: document.activeElement?.getAttribute("aria-expanded") }
})
check(
  allPresets > 10 && fits.bottom >= 8 && fits.height <= 330 && fits.expanded === "true",
  "the arrow key opens the whole list in a box that fits the window",
  `${allPresets} trackers ${JSON.stringify(fits)}`,
)
await page.keyboard.press("Escape")
await trackers.waitFor({ state: "detached" })
check(await setupPanel.isVisible(), "Escape folds the list away and leaves the dialog open")
await page.keyboard.type("red")
await trackers.waitFor()
await frames(3)
const presets = await trackers.getByRole("option").count()
check(presets > 0 && presets < allPresets, "typing opens the tracker list and narrows it", `${presets} of ${allPresets} left`)
const bestMatch = await trackers.evaluate((list) => {
  const box = list.getBoundingClientRect()
  const selected = list.querySelector("[cmdk-item][data-selected='true']")
  const row = selected?.getBoundingClientRect()
  return {
    name: selected?.firstElementChild?.textContent ?? null,
    first: selected !== null && selected === list.querySelector("[cmdk-item]"),
    inView: row !== undefined && row.top >= box.top - 1 && row.bottom <= box.bottom + 1,
  }
})
check(bestMatch.first && bestMatch.inView, "the best match in the tracker list is selected and in view", bestMatch.name ?? "nothing selected")
await shot("setup-pick", page)
await page.keyboard.press("Enter")
await page.waitForSelector(".sheet-form")
const fields = await page.locator(".sheet-fields > .form-field").count()
check(fields > 0 && !(await page.locator(".sheet-fields details").evaluate((details) => details.open)), "a tracker asks only for what it needs, with the rest folded away", `${fields} fields`)
await shot("setup-form", page.locator("[data-panel='setup']"))
await page.getByRole("button", { name: "Back to the tracker list" }).click()
await setupPanel.getByRole("combobox", { name: "Your tracker" }).click()
await trackers.getByRole("option").first().waitFor()
check((await trackers.getByRole("option").count()) === allPresets, "back at the start, a click on the search box shows the whole list again")
await page.keyboard.type("redacted")
await frames(3)
const named = await trackers.getByRole("option").evaluateAll((options) => options.map((option) => option.firstElementChild?.textContent ?? ""))
check(named.length === 1 && named[0] === "Redacted", "a tracker’s full name finds that tracker alone, not others that hold the same letters", named.join(", "))
await page.keyboard.press("Escape")
await trackers.waitFor({ state: "detached" })
await page.getByRole("button", { name: /Another network/ }).click()
await page.waitForSelector(".sheet-form")
const firstLabel = await page.locator(".sheet-fields > .form-field label").first().textContent()
check(firstLabel?.trim().startsWith("Server") === true, "a network that is not in the tracker list asks for its server first", firstLabel ?? "no field")
await shot("setup-custom", page.locator("[data-panel='setup']"))
await page.keyboard.press("Escape")

const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR") && !problem.includes("status of 400"))
check(real.length === 0, "no console errors", real.join(" | "))
await browser.close()
console.log(failures.length === 0 ? "chat check passed" : `chat check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
