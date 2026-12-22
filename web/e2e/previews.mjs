import { openPage, openSettings, writeHeaders } from "./browser.mjs"

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}
const shots = process.env.BLABBRR__SHOTS ?? null
const real = (problems) => problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.match(/status of (403|404|502)/))
const until = async (page, test, limit = 8_000) => {
  const end = Date.now() + limit
  while (Date.now() < end) {
    if (await test()) {
      return true
    }
    await page.waitForTimeout(100)
  }
  return false
}
const openRoom = async (page, name) => {
  await page.click(`.room:has-text('${name}')`)
  await page.waitForFunction((name) => document.querySelector(".stage-title h1")?.textContent === name, name)
}
const call = (page, method, path, body) =>
  page.evaluate(
    async ({ method, path, body, headers }) => {
      const answer = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
      return { status: answer.status, body: await answer.json().catch(() => null) }
    },
    { method, path, body, headers: writeHeaders },
  )
const reset = async (page, ids) => {
  await call(page, "PATCH", "api/preferences", { linkPreviews: false, neverPreview: [] })
  for (const id of ids) {
    await call(page, "PUT", `api/buffers/${id}/previews`, { previews: "" })
  }
}
const say = async (page, text) => {
  const box = page.locator(".composer textarea")
  await box.fill(text)
  await box.press("Enter")
  await page.waitForFunction((text) => [...document.querySelectorAll(".row .text")].some((row) => row.textContent?.includes(text)), text)
}
const card = (page, link) => page.locator(`.link-preview:has(a.link-preview-card[href='${link}'])`)
const roomMenu = async (page, name, item) => {
  await page.locator(`.room:has-text('${name}')`).first().click({ button: "right" })
  const menu = page.locator("[role='menu'][data-state='open']")
  await menu.waitFor()
  const labels = await menu.locator("[role='menuitem']").allTextContents()
  if (item !== null) {
    await menu.locator("[role='menuitem']", { hasText: item }).click()
  } else {
    await page.keyboard.press("Escape")
  }
  await menu.waitFor({ state: "detached" })
  await page.getByRole("button", { name: "Settings", exact: true }).waitFor()
  return labels
}

const asked = []
const { browser, page, problems } = await openPage({ width: 1100, height: 850 }, { permissions: ["clipboard-read", "clipboard-write"] })
page.on("request", (request) => {
  const url = new URL(request.url())
  if (url.pathname.endsWith("/preview")) {
    asked.push(url.searchParams.get("link"))
  }
})
await openRoom(page, "#announce")
const announce = Number(await page.evaluate(() => localStorage.getItem("snug.lastRoom")))
await openRoom(page, "#lounge")
const lounge = Number(await page.evaluate(() => localStorage.getItem("snug.lastRoom")))
await reset(page, [lounge, announce])

const tag = Math.floor(Math.random() * 9000) + 1000
const article = "https://example.com/blabbrr"
const photo = "https://example.org/harbor.png"
const notes = "https://example.net/notes"
await say(page, `e2e${tag} worth a read ${article}`)
await say(page, `e2e${tag} the view from here ${photo}`)
await say(page, `e2e${tag} notes ${notes}.`)
await page.waitForTimeout(1200)
check((await page.locator(".link-preview").count()) === 0 && asked.length === 0, "with previews off as they start, no link is opened and no card shows", JSON.stringify(asked))

const labels = await roomMenu(page, "#lounge", null)
check(labels.includes("Show link previews"), "the room menu offers previews for one chat while they are off", JSON.stringify(labels))

const settings = await openSettings(page, "chat")
const group = settings.getByRole("group", { name: "Link previews" })
check(await group.isVisible(), "Chat settings has a Link previews setting")
const save = Promise.withResolvers()
await page.route("**/api/preferences", async (route) => {
  await save.promise
  await route.continue()
}, { times: 1 })
const saving = page.waitForRequest((request) => request.method() === "PATCH" && request.url().endsWith("/api/preferences"))
await group.getByRole("radio", { name: "Show previews" }).click()
await saving
check((await group.getByRole("radio", { name: "Show previews" }).getAttribute("aria-checked")) === "true", "turning previews on shows at once")
await page.keyboard.press("Escape")
await settings.waitFor({ state: "detached" })
check(asked.length === 0, "links stay unopened until the server saves the choice", JSON.stringify(asked))
save.resolve()

check(await until(page, async () => (await card(page, article).count()) > 0, 10_000), "a card shows under the message with a link")
const articleCard = card(page, article).first()
check((await articleCard.locator(".link-preview-title").textContent()) === "blabbrr, the IRC client that stays connected", "the card shows the page title")
check((await articleCard.getAttribute("data-look")) === "wide", "a wide picture sits above the words", await articleCard.getAttribute("data-look"))
const photoCard = card(page, photo).first()
check(await until(page, async () => (await photoCard.count()) > 0 && (await photoCard.getAttribute("data-look")) === "picture"), "a link to a picture shows the picture on its own")
const notesCard = card(page, notes).first()
check(await until(page, async () => (await notesCard.locator(".link-preview-title").textContent().catch(() => "")) === "Release notes for the week"), "a page with only a title shows the title, and the full stop after the link is left out")
const toBottom = await page.evaluate(() => Math.round(-document.querySelector(".scroller").scrollTop))
check(toBottom <= 2, "the chat stays at the newest message while cards come in", `${toBottom}px from the bottom`)
await articleCard.scrollIntoViewIfNeeded()
check(
  await until(page, () => articleCard.locator("img").evaluate((image) => image.complete && image.naturalWidth > 0)),
  "the picture loads through blabbrr, not from the site",
  await articleCard.locator("img").getAttribute("src"),
)
if (shots !== null) {
  await page.screenshot({ path: `${shots}/previews-cards.png` })
}

const viewer = page.getByRole("dialog", { name: "harbor.png from example.org" })
const photoLink = photoCard.locator("a.link-preview-card")
const picture = viewer.locator(".image-viewer-picture")
const shown = () => picture.evaluate((node) => {
  const box = node.getBoundingClientRect()
  return [box.x, box.y, box.width, box.height].map(Math.round).join()
})
const tool = (name) => viewer.getByRole("toolbar").getByRole("button", { name, exact: true })
await photoCard.scrollIntoViewIfNeeded()
await photoLink.click()
check(await until(page, () => viewer.isVisible()), "clicking a picture opens it over the chat")
const tools = await viewer.getByRole("toolbar").getByRole("button").evaluateAll((nodes) => nodes.map((node) => node.getAttribute("aria-label")))
check(tools.join("|") === "Zoom in|Download|Open in browser|More|Close", "the viewer offers zoom, download, the browser, more and close", tools.join("|"))
await picture.evaluate((node) => node.decode())
check(await shown() === "150,175,800,500", "a picture smaller than the window shows at its own size in the middle", await shown())
await tool("Zoom in").click()
check(await until(page, async () => (await shown()) === "-250,-75,1600,1000"), "Zoom in doubles a picture already at its own size", await shown())
check(await tool("Zoom out").isVisible(), "the zoom button then zooms back out")
await page.mouse.move(550, 425)
await page.mouse.down()
await page.mouse.move(450, 375, { steps: 4 })
await page.mouse.up()
check(await shown() === "-350,-125,1600,1000", "dragging pans a zoomed picture", await shown())
check(await viewer.isVisible(), "a drag that ends on the backdrop leaves the viewer open")
await page.keyboard.press("Escape")
check(await until(page, async () => (await shown()) === "150,175,800,500") && (await viewer.isVisible()), "the first Escape fits a zoomed picture", await shown())
await picture.dblclick({ position: { x: 600, y: 250 } })
check(await until(page, async () => (await shown()) === "-450,-75,1600,1000"), "a double-click zooms about the pointer", await shown())
await picture.dblclick()
check(await until(page, async () => (await shown()) === "150,175,800,500"), "and a second one fits the picture again", await shown())
await page.mouse.move(550, 425)
await page.keyboard.down("Control")
await page.mouse.wheel(0, -100)
await page.keyboard.up("Control")
check(await until(page, async () => {
  const [x, y, width, height] = (await shown()).split(",").map(Number)
  return width > 800 && Math.abs(x + width / 2 - 550) <= 1 && Math.abs(y + height / 2 - 425) <= 1
}), "Ctrl and the wheel zoom about the pointer", await shown())
await tool("Zoom out").click()
await until(page, async () => (await shown()) === "150,175,800,500")
await tool("Zoom in").click()
await until(page, async () => (await shown()) === "-250,-75,1600,1000")
await page.mouse.move(550, 425)
await page.mouse.wheel(0, 40)
check(await until(page, async () => (await shown()) === "-250,-115,1600,1000"), "the wheel alone pans a zoomed picture", await shown())
await tool("Zoom out").focus()
await page.keyboard.press("0")
check(await until(page, async () => (await shown()) === "150,175,800,500"), "0 fits the picture while a toolbar button has focus", await shown())
await viewer.focus()
await page.keyboard.press("Escape")
check(await until(page, async () => !(await viewer.isVisible())), "Escape closes the viewer")
check(await until(page, () => photoLink.evaluate((node) => node === document.activeElement)), "focus goes back to the card")
await photoLink.press("Enter")
check(await until(page, () => viewer.isVisible()), "Enter on the card opens the viewer")

await tool("More").click()
const viewerMenu = page.locator("[role='menu'][data-state='open']")
await viewerMenu.waitFor()
const moreLabels = await viewerMenu.locator(":scope > [role='menuitem']").allTextContents()
check(moreLabels.join("|") === "Copy image|Copy link|View details", "More offers the copies and the details", moreLabels.join("|"))
await viewerMenu.getByRole("menuitem", { name: "View details" }).hover()
const details = page.locator(".image-viewer-details")
await details.waitFor()
const facts = await details.locator("[data-slot='dropdown-menu-label']").allTextContents()
check(facts[0] === "harbor.png" && /^\d+(\.\d)? (bytes|KB|MB)$/.test(facts[1] ?? "") && facts[2] === "800 × 500", "View details names the file, its size and its dimensions", facts.join("|"))
await page.keyboard.press("Escape")
await viewerMenu.waitFor({ state: "detached" })
check(await viewer.isVisible(), "closing the menu leaves the viewer open")

const copy = async (item, notice) => {
  await tool("More").click()
  await viewerMenu.getByRole("menuitem", { name: item }).click()
  return until(page, async () => (await page.locator("[data-sonner-toast]", { hasText: notice }).count()) > 0)
}
check(await copy("Copy link", "Link copied."), "Copy link says so")
const notice = page.locator("[data-sonner-toast]", { hasText: "Link copied." })
check(await notice.evaluate((node) => {
  const toaster = node.closest("[data-sonner-toaster]")
  const above = Number(getComputedStyle(toaster).zIndex) > Number(getComputedStyle(document.querySelector(".image-viewer")).zIndex)
  return above && !document.getElementById("root").contains(toaster)
}), "the notice shows above the viewer")
check(await page.evaluate(() => navigator.clipboard.readText()) === photo, "Copy link puts the link on the clipboard")
check(await copy("Copy image", "Image copied."), "Copy image says so")
const copied = await page.evaluate(async () => {
  const [entry] = await navigator.clipboard.read()
  const image = await createImageBitmap(await entry.getType("image/png"))
  return [image.width, image.height].join()
})
check(copied === "800,500", "Copy image puts the picture on the clipboard as a PNG", copied)
await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true }))
check(await copy("Copy link", "Could not copy the link."), "Copy link says so when the browser has no clipboard")
check(await copy("Copy image", "Could not copy the image."), "and so does Copy image")
await page.evaluate(() => delete navigator.clipboard)

const downloading = page.waitForEvent("download")
await tool("Download").click()
const saved = await downloading
check(saved.suggestedFilename() === "harbor.png", "Download saves the picture under its own name", saved.suggestedFilename())
await page.evaluate(() => {
  window.opened = []
  window.open = (...args) => {
    window.opened.push(args)
    return null
  }
})
await tool("Open in browser").click()
const opened = await page.evaluate(() => window.opened)
check(JSON.stringify(opened) === JSON.stringify([[photo, "_blank", "noopener,noreferrer"]]), "Open in browser opens the link in a new tab", JSON.stringify(opened))
if (shots !== null) {
  await page.screenshot({ path: `${shots}/previews-viewer.png` })
}
const [wide, tall] = await page.evaluate(() => [innerWidth, innerHeight])
await page.setViewportSize({ width: 900, height: 700 })
check(await until(page, async () => (await shown()) === "50,100,800,500"), "the picture stays in the middle when the window shrinks", await shown())
await page.setViewportSize({ width: wide, height: tall })
await until(page, async () => (await shown()) === "150,175,800,500")
await page.mouse.click(16, 425)
check(await until(page, async () => !(await viewer.isVisible())), "a click on the backdrop closes the viewer")
await page.mouse.move(1, 1)

await openRoom(page, "#announce")
await page.waitForTimeout(1500)
check(!asked.some((link) => /(releases|projects)\.test/.test(link)) && (await page.locator(".link-preview").count()) === 0, "announce links stay plain and are never opened")
await openRoom(page, "#lounge")

await roomMenu(page, "#lounge", "Hide link previews")
check(await until(page, async () => (await page.locator(".link-preview").count()) === 0), "Hide link previews takes the cards away at once")
check(await until(page, async () => (await page.locator("[data-sonner-toast]", { hasText: "Links in #lounge stay plain now" }).count()) > 0), "a toast says what changed")
const before = asked.length
await roomMenu(page, "#lounge", "Show link previews")
check(await until(page, async () => (await card(page, article).count()) > 0), "Show link previews brings them back")
check(asked.length === before, "the cards come back without asking the server again", `${asked.length - before} asks`)

await articleCard.hover()
await articleCard.locator(".link-preview-menu").click()
const cardMenu = page.locator("[role='menu'][data-state='open']")
await cardMenu.waitFor()
const cardLabels = await cardMenu.locator("[role='menuitem']").allTextContents()
check(cardLabels.join("|") === "Never preview example.com|Hide link previews in #lounge", "the card's menu offers the site and the chat", JSON.stringify(cardLabels))
await cardMenu.locator("[role='menuitem']", { hasText: "Never preview example.com" }).click()
check(await until(page, async () => (await card(page, article).count()) === 0), "Never preview takes that site's cards away at once")
check((await card(page, photo).count()) > 0, "other sites keep their cards")
const undo = page.locator("[data-sonner-toast]", { hasText: "Links to example.com stay plain now" }).getByRole("button", { name: "Undo" })
check(await until(page, () => undo.isVisible()), "the toast offers Undo")
await undo.click()
check(await until(page, async () => (await card(page, article).count()) > 0), "Undo brings the site's card back")

await articleCard.click({ button: "right" })
await page.locator("[role='menu'][data-state='open'] [role='menuitem']", { hasText: "Never preview example.com" }).click()
await until(page, async () => (await card(page, article).count()) === 0)
const panel = await openSettings(page, "chat")
const chip = panel.getByRole("button", { name: "Preview example.com again" })
check(await chip.isVisible(), "Settings lists the site that stays plain")
await chip.click()
check(await until(page, async () => (await panel.getByRole("button", { name: "Preview example.com again" }).count()) === 0), "removing it there shows the site again")
await page.keyboard.press("Escape")
check(await until(page, async () => (await card(page, article).count()) > 0), "and its card comes back")

await roomMenu(page, "#announce", "Show link previews")
const own = await openSettings(page, "chat")
const follow = own.getByRole("button", { name: "Let #announce follow this setting" })
check(await follow.isVisible(), "Settings lists a chat that chose its own previews")
await follow.click()
check(await until(page, async () => (await own.getByRole("button", { name: "Let #announce follow this setting" }).count()) === 0), "it can go back to following the setting")
await page.keyboard.press("Escape")

await page.setViewportSize({ width: 390, height: 800 })
await page.waitForTimeout(400)
await openRoom(page, "#lounge").catch(() => {})
const fits = await page.evaluate(() => [...document.querySelectorAll(".link-preview")].every((card) => card.getBoundingClientRect().right <= window.innerWidth + 1))
check(fits, "on a phone every card fits the screen")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/previews-phone.png` })
}

await reset(page, [lounge, announce])
const quiet = real(problems)
check(quiet.length === 0, "the console stays clean", quiet.join(" | "))
await browser.close()
if (failures.length > 0) {
  process.exit(1)
}
console.log("previews check passed")
