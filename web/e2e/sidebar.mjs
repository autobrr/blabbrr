import { openPage, writeHeaders } from "./browser.mjs"

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const long = "#achannelnamethatgoesonandonandonwithoutanyendinsight"
const layouts = [
  ["desktop", { width: 1280, height: 800 }, {}],
  ["phone", { width: 390, height: 844 }, { isMobile: true, hasTouch: true }],
]
for (const [name, viewport, options] of layouts) {
  const { browser, page, problems } = await openPage(viewport, options)
  const added = await page.evaluate(
    async ({ long, writeHeaders }) => {
      const answer = await fetch("api/networks", {
        method: "POST",
        headers: writeHeaders,
        body: JSON.stringify({ preset: "custom", values: { nick: "wide" }, address: "127.0.0.1:1", tls: false, channels: [long] }),
      })
      return answer.ok ? (await answer.json()).id : null
    },
    { long, writeHeaders },
  )
  if (name === "phone") {
    await page.getByRole("button", { name: "Show networks and channels" }).tap()
    await page.locator(".panes[data-shown='start']").waitFor()
  }
  const room = page.locator(".room", { hasText: long })
  await room.scrollIntoViewIfNeeded()
  await room.waitFor()
  const measured = await room.evaluate((row) => {
    const scroll = row.closest(".sidebar-scroll")
    const label = row.querySelector(".room-name")
    return {
      scroll: scroll.scrollWidth - scroll.clientWidth,
      within: row.getBoundingClientRect().left >= 0 && Math.round(row.getBoundingClientRect().right) <= Math.min(innerWidth, Math.round(scroll.getBoundingClientRect().right)),
      cut: label.scrollWidth > label.clientWidth && getComputedStyle(label).textOverflow === "ellipsis",
    }
  })
  check(added !== null && measured.scroll === 0, `${name}: a long channel name never makes the sidebar scroll sideways`, JSON.stringify(measured))
  check(measured.within && measured.cut, `${name}: the long name stops at the sidebar's edge with an ellipsis`, JSON.stringify(measured))
  if (added !== null) {
    await page.evaluate(async ({ id, writeHeaders }) => fetch(`api/networks/${id}`, { method: "DELETE", headers: writeHeaders }), { id: added, writeHeaders })
  }
  const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR"))
  check(real.length === 0, `${name}: the console stays clean`, real.join(" | "))
  await browser.close()
}

const desktop = await openPage(...layouts[0].slice(1))
const phone = await openPage(...layouts[1].slice(1))
const sessions = [desktop, phone]
for (const { page } of sessions) page.setDefaultTimeout(10_000)
const heading = (page, text) => page.locator(".stage-title h1", { hasText: text }).waitFor()
const chats = (page) => page.locator('[data-panel="chats"]')
const asked = (page) => page.locator('[data-panel="close-chats"]')
const pick = (page, name) => chats(page).getByRole("checkbox", { name: new RegExp("^" + name + " ") })
const manage = async (page) => {
  await page.keyboard.press("Control+k")
  await page.keyboard.type("private chats")
  await page.keyboard.press("Enter")
  await chats(page).waitFor()
}
const focused = (control) => control.and(control.page().locator(":focus")).waitFor({ timeout: 3_000 }).then(() => true, () => false)
const write = async (page, text) => {
  await page.locator(".composer textarea").fill(text)
  await page.locator(".composer textarea").press("Enter")
}
for (const name of ["zeph", "CopperComet"]) {
  await write(desktop.page, `/query ${name} hello from the desktop`)
  await heading(desktop.page, name)
  await desktop.page.locator("article.row[data-self]", { hasText: "hello from the desktop" }).waitFor()
}
await write(desktop.page, "/query CopperComet")
await desktop.page.waitForFunction(() => document.querySelector(".composer textarea").value === "")
await desktop.page.locator(".composer textarea").fill("a private draft")
await desktop.page.locator(".sidebar .room", { hasText: "zeph" }).click({ button: "right" })
await desktop.page.getByRole("menuitem", { name: "Pin conversation" }).click()
await desktop.page.locator('[data-group="pinned"] .room', { hasText: "zeph" }).waitFor()
for (const { page } of sessions) await manage(page)

const filter = chats(phone.page).getByRole("searchbox")
await filter.tap()
await phone.page.keyboard.type("zeph")
await pick(phone.page, "zeph").tap()
await filter.fill("copper")
await pick(phone.page, "CopperComet").tap()
const close = (page) => chats(page).locator("button[type=submit]")
check(await close(phone.page).textContent() === "Close 2 chats" && await chats(phone.page).locator("[data-hidden-chats]").count() === 1, "phone: a chat stays selected when the filter hides it")
await close(phone.page).tap()
check(await focused(asked(phone.page).getByRole("button", { name: "Cancel" })), "phone: the confirmation starts on Cancel")
check(await asked(phone.page).getByRole("checkbox").count() === 0, "phone: a draft on the desktop stays unknown")
await asked(phone.page).getByRole("button", { name: "Cancel" }).tap()
await asked(phone.page).waitFor({ state: "detached" })
check(await focused(close(phone.page)), "phone: cancelling returns to the button")

for (const name of ["zeph", "CopperComet"]) await pick(desktop.page, name).click()
await close(desktop.page).click()
const confirm = asked(desktop.page).getByRole("button", { name: "Close", exact: true })
check(await confirm.isDisabled(), "desktop: a draft needs its own confirmation")
check((await asked(desktop.page).textContent()).includes("Pinned: 1 · Unread: 0 · Drafts: 1"), "desktop: the confirmation counts the pin and the draft", await asked(desktop.page).textContent())
await asked(desktop.page).getByRole("checkbox").click()
await confirm.click()
await chats(desktop.page).getByRole("status").filter({ hasText: "Closed 2 chats." }).waitFor()
await pick(phone.page, "CopperComet").waitFor({ state: "detached" })
check(await close(phone.page).isDisabled(), "phone: chats that close on another device leave the selection")
await desktop.page.keyboard.press("Escape")
await chats(desktop.page).waitFor({ state: "detached" })
check(!await desktop.page.locator(".stage-title h1", { hasText: "CopperComet" }).count(), "desktop: closing the open chat moves to another conversation")

await write(desktop.page, "/query ZEPH")
await heading(desktop.page, "zeph")
await desktop.page.locator('[data-group="pinned"] .room', { hasText: "zeph" }).waitFor()
await desktop.page.locator("article.row[data-self]", { hasText: "hello from the desktop" }).waitFor()
check(true, "desktop: opening a chat by nickname restores its pin and history")
await write(desktop.page, "/query coppercomet")
await heading(desktop.page, "CopperComet")
check(await desktop.page.locator(".composer textarea").inputValue() === "a private draft", "desktop: the draft comes back with its chat")
for (const { browser, problems } of sessions) {
  const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR"))
  check(real.length === 0, "two sessions: the console stays clean", real.join(" | "))
  await browser.close()
}

if (failures.length > 0) {
  console.log(`${failures.length} sidebar checks failed`)
  process.exit(1)
}
console.log("sidebar check passed")
