import { demoNick, dismissPanel, openPage, openSettings, writeHeaders } from "./browser.mjs"
import { ircVisitor, visitLounge } from "./visitor.mjs"

const shots = process.argv[2] ?? null
const { browser, context, page, problems } = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}
const shot = async (name) => {
  if (shots !== null) {
    await page.screenshot({ path: `${shots}/${name}.png` })
  }
}
const settle = () => page.evaluate(() => new Promise((resolve) => {
  let left = 20
  const tick = () => (--left <= 0 ? resolve() : requestAnimationFrame(tick))
  requestAnimationFrame(tick)
}))
const smallFields = () => page.evaluate(() =>
  [...document.querySelectorAll("input:not([type='checkbox']):not([type='hidden']), textarea, select")]
    .filter((field) => field.getClientRects().length > 0)
    .map((field) => ({ name: field.getAttribute("aria-label") ?? field.labels?.[0]?.textContent ?? field.placeholder ?? field.tagName, size: parseFloat(getComputedStyle(field).fontSize) }))
    .filter((field) => field.size < 16)
    .map((field) => `${field.name} at ${field.size}px`),
)
const fieldsZoomFree = async (where) => {
  const small = await smallFields()
  check(small.length === 0, `every field ${where} is at least 16px, so iOS does not zoom in on it`, small.join(", "))
}
const setup = page.locator("[data-panel='setup']")
const tracker = setup.getByRole("combobox", { name: "Your tracker" })
const trackers = page.getByRole("listbox", { name: "Your tracker" })
const checkFolded = async () => {
  await tracker.waitFor()
  check((await tracker.getAttribute("aria-expanded")) === "false" && (await trackers.count()) === 0, "the tracker list stays hidden until requested")
}
const openSetup = async () => {
  if ((await page.locator(".panes[data-shown='start']").count()) === 0) {
    await page.getByRole("button", { name: "Show networks and channels" }).click()
    await page.waitForSelector(".panes[data-shown='start']")
  }
  await page.locator(".add-network").click()
  await setup.waitFor()
  await checkFolded()
  await page.waitForFunction(() => document.querySelector("[data-panel='setup']")?.getAnimations().length === 0)
  await settle()
}
const footer = () => setup.evaluate((panel) => {
  const body = panel.querySelector(".sheet-body")
  return {
    panel: Math.round(panel.getBoundingClientRect().bottom),
    foot: Math.round(panel.querySelector(".sheet-foot").getBoundingClientRect().bottom),
    scrolls: body.scrollHeight > body.clientHeight,
    button: panel.querySelector(".sheet-foot button[type='submit']")?.textContent,
  }
})
const autofillFree = () => setup.evaluate((panel) => ({
  passwords: panel.querySelectorAll("input[type='password']").length,
  open: [...panel.querySelectorAll("input:not([type='checkbox'])")].filter((field) => field.autocomplete !== "off" || !field.hasAttribute("data-1p-ignore")).map((field) => field.labels?.[0]?.textContent ?? field.getAttribute("aria-label")),
}))
const pick = async (name) => {
  await tracker.fill(name)
  await trackers.getByRole("option").filter({ hasText: name }).first().tap()
  await page.waitForSelector(".sheet-form")
  await settle()
}

await fieldsZoomFree("on the channel screen")

const paperclip = page.getByRole("button", { name: "Attach a file" })
const target = await paperclip.boundingBox()
check(target.width >= 44 && target.height >= 44, "the paperclip has a full touch target when uploads are available")
await paperclip.tap()
const [chooser] = await Promise.all([page.waitForEvent("filechooser"), page.getByRole("button", { name: "Choose files" }).tap()])
await chooser.setFiles([])

await page.evaluate(() => {
  window.realInnerHeight = Object.getOwnPropertyDescriptor(window, "innerHeight")
})
const iosKeyboard = (height, top = 0) => page.evaluate(async ([visible, top]) => {
  Object.defineProperty(visualViewport, "offsetTop", { configurable: true, value: top })
  if (visible === null) {
    delete visualViewport.height
    delete visualViewport.offsetTop
    Object.defineProperty(window, "innerHeight", window.realInnerHeight)
  } else {
    Object.defineProperty(visualViewport, "height", { configurable: true, get: () => visible })
    Object.defineProperty(window, "innerHeight", { configurable: true, get: () => visible })
  }
  visualViewport.dispatchEvent(new Event("resize"))
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
}, [height, top])

const fullTouchTarget = (button) => button.evaluate(node => {
  const { x, y, width, height } = node.getBoundingClientRect()
  const hit = (dx, dy) => node.contains(document.elementFromPoint(x + width / 2 + dx, y + height / 2 + dy))
  return [-21, 21].every(d => hit(d, 0) && hit(0, d))
})
const overview = page.locator(".pane-side[data-pane='start']")
const composer = page.locator(".composer textarea")
const openOverview = async () => {
  await page.getByRole("button", { name: "Show networks and channels" }).tap()
  await page.waitForSelector(".panes[data-shown='start']")
}
const destinations = overview.getByRole("tablist", { name: "Browse conversations" })
const chooseDestination = async name => {
  const button = destinations.getByRole("tab", { name, exact: true })
  await button.tap({ timeout: 3000 })
  check(await button.getAttribute("aria-selected") === "true", name + " is selected in the overview")
}
const guest = await visitLounge(page, "Willow")
try {
  const nick = await demoNick(page)
  guest.send(`PRIVMSG ${nick} :Willow checking in`)
  guest.send(`PRIVMSG ${nick} :Did the map arrive?`)
  await page.waitForFunction(() => document.querySelector(".phone-menu .phone-number")?.textContent === "2")
  const menu = page.getByRole("button", { name: "Show networks and channels" })
  check(await menu.getAttribute("aria-description") === "2 unread in other conversations", "the menu reports new messages outside the open chat")
  const menuSize = await menu.evaluate(button => {
    const header = button.closest(".stage-head")
    return {
      header: header.getBoundingClientRect().height,
      expected: parseFloat(getComputedStyle(header).minBlockSize),
    }
  })
  check(await fullTouchTarget(menu) && Math.abs(menuSize.header - menuSize.expected) < 1, "the numbered menu keeps a 44px touch target without growing the header", JSON.stringify(menuSize))
  await shot("chat-unread")
  await composer.fill("Keep this draft")
  await openOverview()
  await destinations.waitFor({ timeout: 3000 })
  check((await destinations.getByRole("tab").count()) === 4, "all four destinations are in the channel drawer")
  await shot("overview-channels")
  const channels = destinations.getByRole("tab", { name: "Channels" })
  await channels.press("ArrowLeft")
  const history = destinations.getByRole("tab", { name: "History", selected: true })
  await history.waitFor({ timeout: 2000 })
  const panel = overview.getByRole("tabpanel", { name: "History" })
  check(await history.getAttribute("aria-controls") === await panel.getAttribute("id"), "the selected tab names and controls the displayed panel")
  await history.press("ArrowRight")
  await destinations.getByRole("tab", { name: "Channels", selected: true }).waitFor({ timeout: 2000 })
  check(await channels.evaluate(tab => tab === document.activeElement && tab.getAttribute("aria-selected") === "true"), "arrow keys wrap focus and selection across tabs")
  await chooseDestination("DMs")
  check((await overview.locator(".room:has-text('Willow')").count()) === 1, "a new private chat appears in DMs")
  check(await destinations.getByRole("tab", { name: "DMs" }).getAttribute("aria-description") === "2 unread", "DMs show their unread total")
  await shot("overview-dms")
  check((await overview.locator(".network-head").count()) === 0, "DMs have their own list")
  const directMenu = overview.getByRole("button", { name: "Direct messages options" })
  check(await fullTouchTarget(directMenu), "the first chat leaves the Direct messages menu a 44px touch target")
  const numbers = () => page.evaluate(() => {
    const read = (parent) => {
      const badge = parent?.querySelector(".phone-number")
      return badge ? badge.textContent + (badge.hasAttribute("data-personal") ? " red" : " gray") : "none"
    }
    const tab = (name) => read([...document.querySelectorAll(".overview-dock [role='tab']")].find((node) => node.textContent.endsWith(name)))
    return { dms: tab("DMs"), mentions: tab("Mentions"), menu: read(document.querySelector(".phone-menu")) }
  })
  const showsNumbers = async (wanted, label) => {
    const deadline = Date.now() + 5000
    let shown = await numbers()
    while (JSON.stringify(shown) !== JSON.stringify(wanted) && Date.now() < deadline) {
      await page.waitForTimeout(50)
      shown = await numbers()
    }
    check(JSON.stringify(shown) === JSON.stringify(wanted), label, JSON.stringify(shown))
  }
  const exclude = (kind, excluded) => page.evaluate(async ([kind, excluded, headers]) => {
    const { buffers } = await new Promise((resolve) => {
      const source = new EventSource("api/events")
      source.addEventListener("snapshot", (event) => {
        source.close()
        resolve(JSON.parse(event.data))
      })
    })
    const { id } = buffers.find((room) => room.kind === kind && (kind === "server" || room.name === "Willow"))
    const response = await fetch(`api/buffers/${id}/mentions`, { method: "PUT", headers, body: JSON.stringify({ excluded }) })
    if (!response.ok) throw new Error("The choice answered " + response.status)
  }, [kind, excluded, writeHeaders])
  const ferry = ircVisitor("FerryLane")
  await ferry.ready
  ferry.send(`NOTICE ${nick} :${nick}, the ferry is late`)
  await showsNumbers({ dms: "2 red", mentions: "2 red", menu: "2 red" }, "a private chat is red on the DMs tab, Mentions and the menu")
  await exclude("query", true)
  await showsNumbers({ dms: "2 gray", mentions: "none", menu: "2 gray" }, "a private chat outside Mentions keeps a gray total")
  await shot("overview-excluded")
  await exclude("server", false)
  await showsNumbers({ dms: "2 gray", mentions: "1 red", menu: "1 red" }, "an included network notice counts on Mentions and the menu")
  await shot("overview-notices")
  await exclude("server", true)
  await exclude("query", false)
  await showsNumbers({ dms: "2 red", mentions: "2 red", menu: "2 red" }, "both choices can be undone")
  ferry.close()
  await chooseDestination("Mentions")
  await overview.getByRole("searchbox", { name: "Search mentions" }).waitFor()
  await overview.locator(".hit", { hasText: "Willow checking in" }).first().waitFor()
  await page.touchscreen.tap(365, 340)
  await page.waitForSelector(".panes[data-shown='chat']")
  guest.send(`PRIVMSG ${nick} :Arrived while reading`)
  await page.waitForFunction(() => document.querySelector(".phone-menu .phone-number")?.textContent === "3")
} finally {
  guest.close()
}
await openOverview()
const newMention = overview.locator(".hit", { hasText: "Arrived while reading" }).first()
const updated = await newMention.waitFor({ timeout: 3000 }).then(() => true, () => false)
check(updated, "returning to Mentions shows new messages that arrived with the drawer closed")
await chooseDestination("History")
const historyField = overview.getByRole("searchbox", { name: "Search history" })
await historyField.waitFor()
check(!(await historyField.evaluate(field => field === document.activeElement)), "changing tabs keeps the keyboard closed")
await historyField.fill("Willow checking in")
await overview.locator(".hit", { hasText: "Willow checking in" }).first().waitFor()
await shot("overview-history")
const scopes = await overview.locator(".search-place").evaluateAll(items => items.map(item => item.getBoundingClientRect().height))
check(scopes.length === 2 && scopes.every(height => height >= 44), "History has two full-size touch targets for the search scope")
await iosKeyboard(240)
const results = await overview.locator(".search-results").boundingBox()
check(results.height >= 80 && results.y + results.height <= 240, "history results fit above the keyboard even in a short viewport", JSON.stringify(results))
await iosKeyboard(null)
await chooseDestination("Channels")
check((await overview.locator(".room:has-text('Willow')").count()) === 0, "Channels leaves out private chats")
await overview.getByRole("button", { name: "Mark all as read", exact: true }).tap()
await page.waitForSelector(".phone-menu .phone-number", { state: "detached" })
check((await overview.locator(".overview-clear").count()) === 0, "marking the overview read clears both badges and the action")
await overview.locator(".room[aria-current=page]").first().tap()
await page.waitForSelector(".panes[data-shown='chat']")
check(await composer.inputValue() === "Keep this draft", "returning from the overview keeps the draft")
const touches = await context.newCDPSession(page)
const swipe = async (target, dx) => {
  const { x, y, width, height } = await target.boundingBox()
  const at = { x: x + width * 0.75, y: y + height / 2 }
  await touches.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [at] })
  for (let step = 1; step <= 12; step++) {
    await touches.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: Math.max(1, at.x + dx * step / 12), y: at.y }] })
    await page.waitForTimeout(16)
  }
  await touches.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] })
  await page.waitForTimeout(400)
}
const letter = overview.locator(".room-row", { hasText: "Willow" })
const letterRoom = letter.locator(".room")
const letterClose = letter.locator(".room-close")
const offersClose = () => letterClose.evaluate((button) => getComputedStyle(button).opacity === "1")
const drawer = () => page.locator(".panes").getAttribute("data-shown")
const title = () => page.locator(".stage-title h1").textContent()
const talking = await title()
await openOverview()
await chooseDestination("DMs")
await swipe(letterRoom, -24)
check(await drawer() === "start" && !(await offersClose()), "an abandoned swipe on a private chat hides Close again")
const resting = await letterRoom.boundingBox()
await swipe(letterRoom, -300)
const revealed = await letterClose.boundingBox()
check(await drawer() === "start" && await offersClose() && (await letterRoom.boundingBox()).x === resting.x, "a full swipe on a private chat shows Close and leaves the chat open")
check(revealed.width >= 44 && revealed.height >= 44 && (await letterClose.innerText()) === "Close", "Close is a full-size touch target", JSON.stringify(revealed))
const network = await letterRoom.locator(".room-network").boundingBox()
check(network.x + network.width <= revealed.x, "The network name stays visible beside Close")
await shot("overview-close")
await letterRoom.tap({ position: { x: 100, y: 20 } })
await page.waitForTimeout(300)
const returned = await letterRoom.boundingBox()
check(await drawer() === "start" && await title() === talking && !(await offersClose()) && returned.x === resting.x, "tapping the row hides Close without opening the chat")
await swipe(letterRoom, -300)
await letterClose.tap()
await letter.waitFor({ state: "detached" })
check(await drawer() === "start" && await title() === talking, "tapping Close closes only that chat")
await chooseDestination("Channels")
await swipe(overview.locator(".room:has-text('#help')"), -300)
await page.waitForSelector(".panes[data-shown='chat']")
check(await title() === talking, "swiping a channel goes back to the chat")
await composer.fill("/query Willow")
await composer.press("Enter")
await page.locator(".stage-title h1", { hasText: "Willow" }).waitFor()
await page.locator(".row", { hasText: "Willow checking in" }).waitFor()
check(true, "opening the private chat again brings back its history")
await openOverview()
await chooseDestination("Channels")
await overview.locator(".room", { hasText: talking }).first().tap()
await page.waitForFunction(name => document.querySelector(".stage-title h1")?.textContent === name, talking)
await openOverview()
await chooseDestination("DMs")
const edge = await letterRoom.boundingBox()
await page.touchscreen.tap(edge.x + edge.width - 14, edge.y + edge.height / 2)
await page.locator(".stage-title h1", { hasText: "Willow" }).waitFor()
check(true, "a tap at the end of the row opens the chat, because the hidden button takes no touch")
await openOverview()
await chooseDestination("Channels")
await overview.locator(".room", { hasText: talking }).first().tap()
await page.waitForFunction(name => document.querySelector(".stage-title h1")?.textContent === name, talking)
await settle()
const dock = await destinations.boundingBox()
check(dock.x + dock.width <= 1, "the tabs stay outside the chat")
await composer.fill("")

await page.locator(".stage-head").getByRole("button", { name: "Search history" }).click()
await page.waitForSelector("[data-panel='search']")
await fieldsZoomFree("in search")
await page.keyboard.press("Escape")
await page.waitForSelector("[data-panel='search']", { state: "detached" })

await openSetup()
const shape = await setup.evaluate((panel) => ({ slot: panel.dataset.slot, bottom: Math.round(panel.getBoundingClientRect().bottom), typing: document.activeElement?.matches("input, textarea") ?? false }))
check(shape.slot === "drawer-content" && shape.bottom === 844, "on a phone, adding a network opens a drawer from the bottom edge", `${shape.slot} ending at ${shape.bottom}px`)
check((await setup.boundingBox()).height < 360, "the drawer fits the folded picker and both network actions")
check(!shape.typing, "the drawer opens without calling up the keyboard")
await fieldsZoomFree("in the tracker list")
await shot("setup-drawer")
await setup.getByRole("button", { name: "Show the list" }).tap()
await trackers.waitFor()
await settle()
await shot("setup-list")
const count = await trackers.getByRole("option").count()
check(count > 10 && (await tracker.getAttribute("aria-expanded")) === "true", "the arrow shows all trackers", String(count))
check(!(await tracker.evaluate((input) => input === document.activeElement)), "browsing the list leaves the keyboard down")
await setup.getByRole("button", { name: "Hide the list" }).tap()
await trackers.waitFor({ state: "detached" })
await tracker.tap()
await trackers.waitFor()
await tracker.fill("redacted")
await trackers.getByRole("option", { name: /Redacted/ }).waitFor()
check((await trackers.getByRole("option").count()) === 1, "typing narrows the list to the matching tracker")
await page.keyboard.press("Escape")
await trackers.waitFor({ state: "detached" })
await checkFolded()
await page.getByRole("button", { name: "Close", exact: true }).click()
await setup.waitFor({ state: "detached" })
check(true, "the close button closes the drawer")

await openSetup()
const handle = await setup.boundingBox()
await page.mouse.move(handle.x + handle.width / 2, handle.y + 8)
await page.mouse.down()
for (let step = 1; step <= 12; step++) {
  await page.mouse.move(handle.x + handle.width / 2, handle.y + 8 + step * 40)
}
await page.mouse.up()
const swiped = await setup.waitFor({ state: "detached", timeout: 3000 }).then(() => true, () => false)
check(swiped, "swiping the drawer down closes it")

await openSetup()
await pick("BeyondHD")
await fieldsZoomFree("in the tracker form")
const beyond = await footer()
check(beyond.foot === beyond.panel && beyond.button === "Connect to BeyondHD", "the connect button sits in a footer pinned to the bottom of the drawer", JSON.stringify(beyond))
const autofill = await autofillFree()
check(autofill.passwords === 0 && autofill.open.length === 0, "no field in the tracker form is a password field or open to password managers", JSON.stringify(autofill))
const invite = page.locator("fieldset.invite")
const parts = await invite.locator(".form-field label").allTextContents()
check(parts.length === 1 && parts[0] === "IRC key", "the invite command asks only for the part the person fills in", parts.join(", "))
const empty = await invite.locator(".invite-preview").textContent()
check(empty.includes("Millie identify") && empty.includes("IRC key") && !empty.includes("IRCKEY"), "the preview shows the chat invite with the part still to fill in named", empty)
const keyPage = await invite.locator("small a").getAttribute("href")
check(keyPage === "https://beyond-hd.me/settings/security/irckey", "the key field links to the page on the tracker that shows the key", keyPage ?? "no link")
const chatChannels = await page.getByRole("textbox", { name: "Channels", exact: true }).inputValue()
check(chatChannels === "#beyondhd", "a tracker a member checked starts with its chat channel filled in", chatChannels)
await page.getByLabel("IRC key", { exact: true }).fill("k3y-s3cret")
const masked = await invite.locator(".invite-preview").textContent()
check(!masked.includes("k3y-s3cret") && masked.includes("••••••"), "the preview hides the key", masked)
const mask = () => page.getByLabel("IRC key", { exact: true }).evaluate((field) => `${field.type} ${getComputedStyle(field).getPropertyValue("-webkit-text-security")}`)
const hidden = await mask()
await invite.getByRole("button", { name: "Show" }).click()
const shown = await mask()
check(hidden === "text disc" && shown === "text none", "the key is masked without being a password field, and can be shown to check it", `${hidden} then ${shown}`)
const helps = await setup.locator(".sheet-fields small").allTextContents()
const forBots = helps.filter((help) => /\b(bot|autobrr|autodl)\b/i.test(help) && !help.includes("blabbrr sends"))
check(forBots.length === 0, "no help text is written for an announce bot", forBots.join(" | "))
await shot("setup-invite")
await page.getByRole("button", { name: "Back to the tracker list" }).click()
await checkFolded()
check(true, "the back arrow returns to the tracker list")

await pick("Redacted")
await page.getByLabel("Nick", { exact: true }).fill("silt")
const username = await page.getByLabel("Site username", { exact: true }).inputValue()
check(username === "silt", "the site username starts as the nick", username)
await page.getByLabel("Site username", { exact: true }).fill("s1lt")
await page.getByLabel("Nick", { exact: true }).fill("silty")
const kept = await page.getByLabel("Site username", { exact: true }).inputValue()
check(kept === "s1lt", "a site username the person typed stays when the nick changes", kept)
await page.getByLabel("IRC key", { exact: true }).fill("k3y")
const announceBefore = await page.locator("fieldset.invite").count()
await page.locator("[data-panel='setup'] summary").click()
await page.getByText(/Also join #red-announce/).click()
const announcePreview = await page.locator("fieldset.invite").nth(1).locator(".invite-preview").textContent()
const keyFields = await page.getByLabel("IRC key", { exact: true }).count()
const long = await footer()
check(long.scrolls && long.foot === long.panel, "a form taller than the drawer scrolls under a footer that stays put", JSON.stringify(long))
await shot("setup-footer")
check(announceBefore === 1 && announcePreview.includes("Drone enter #red-announce s1lt ••••••") && keyFields === 1, "the announce invite shows up only when you join the announce channels, and reuses the key you typed", `${announceBefore} invite before, ${keyFields} key field, ${announcePreview}`)
await page.getByRole("button", { name: "Type the whole command instead" }).first().click()
const whole = await page.getByLabel("Invite command", { exact: true }).inputValue()
check(whole === "Drone enter #redacted s1lt k3y", "typing the whole command starts from the parts already filled in", whole)
await page.getByRole("button", { name: "Back to the tracker list" }).click()
await checkFolded()
await pick("HDBits")
await page.getByLabel("Invite key", { exact: true }).fill("chat-k3y")
await page.locator("[data-panel='setup'] summary").click()
await page.getByText(/Also join #hdbits.announce/).click()
const hdbKeys = await page.locator("fieldset.invite .form-field label").allTextContents()
check(hdbKeys.join(", ") === "Invite key, IRC key", "a tracker with its own key for chat asks for the announce key apart", hdbKeys.join(", "))
await page.getByRole("button", { name: "Back to the tracker list" }).click()
await checkFolded()
await pick("BroadcasTheNet")
const btnHint = await setup.locator(".setup-hint").textContent()
check(!btnHint.includes("invite command"), "a tracker that only links the nick once does not promise an invite on every connect", btnHint)
const btnNickHelp = await page.getByLabel("Nick", { exact: true }).evaluate((field) => field.parentElement.querySelector("small")?.textContent ?? "")
check(btnNickHelp.includes("BTN username"), "the nick help says what BTN requires", btnNickHelp)
const btnChannels = await page.getByRole("textbox", { name: "Channels", exact: true }).inputValue()
check(btnChannels === "#BTN", "BTN starts with its chat channel", btnChannels)
await page.getByLabel("Nick", { exact: true }).fill("silt")
const link = page.locator("fieldset.invite")
const linkLegend = await link.locator("legend").textContent()
const linkPreview = await link.locator(".invite-preview").textContent()
check(linkLegend === "Link your nick to BroadcasTheNet" && linkPreview.includes("CableGuy IDENTIFY silt") && linkPreview.includes("IRC key"), "BTN offers the one-time CableGuy link with the username filled in from the nick", `${linkLegend}: ${linkPreview}`)
const linkHelp = await link.locator(":scope > small").textContent()
check(linkHelp.startsWith("First time only."), "the link says it is only for the first time", linkHelp)
const linkKey = page.getByLabel("IRC key", { exact: true })
check((await linkKey.getAttribute("required")) === null, "a returning member can leave the key empty")
check((await link.locator("small a").getAttribute("href")) === "https://broadcasthe.net/user.php?action=edit#section4.editprofile", "the key links to the IRC part of the BTN profile")
await shot("setup-btn")
await page.getByRole("button", { name: "Back to the tracker list" }).click()
await checkFolded()
await pick("AnimeBytes")
const unknownChannels = await page.getByRole("textbox", { name: "Channels", exact: true }).evaluate((field) => ({ value: field.value, help: field.parentElement.querySelector("small")?.textContent ?? "", folded: field.closest("details") !== null }))
check(unknownChannels.value === "" && !unknownChannels.folded && unknownChannels.help.includes("IRC page"), "a tracker nobody checked yet asks for its chat channels up front", JSON.stringify(unknownChannels))
await page.getByRole("button", { name: "Close", exact: true }).click()
await setup.waitFor({ state: "detached" })

const cdp = await context.newCDPSession(page)
await cdp.send("Emulation.setSafeAreaInsetsOverride", { insets: { bottom: 34 } })
const bottoms = () => page.evaluate(() => {
  const panel = document.querySelector("[data-panel='setup']")
  const body = panel.querySelector(".sheet-body").getBoundingClientRect()
  const field = document.activeElement.getBoundingClientRect()
  const pad = (selector) => getComputedStyle(document.querySelector(selector)).paddingBottom
  return {
    field: document.activeElement.labels?.[0]?.textContent,
    seen: field.top >= body.top && field.bottom <= body.bottom,
    foot: pad("[data-panel='setup'] .sheet-foot"),
    composer: pad(".composer"),
    panel: Math.round(panel.getBoundingClientRect().bottom),
  }
})
await openSetup()
await tracker.tap()
await trackers.waitFor()
await iosKeyboard(360)
await tracker.fill("redacted")
const redacted = trackers.getByRole("option", { name: /Redacted/ })
await redacted.waitFor()
await settle()
const result = await redacted.boundingBox()
check(result.y >= 0 && result.y + result.height <= 360, "the matching tracker fits above the phone keyboard", JSON.stringify(result))
await redacted.tap()
await setup.locator(".sheet-form").waitFor()
await iosKeyboard(null)
await setup.getByRole("button", { name: "Back to the tracker list" }).tap()
await checkFolded()
await page.getByRole("button", { name: /Import from soju/ }).click()
await page.waitForSelector(".sheet-form")
await settle()
await page.getByLabel("Password", { exact: true }).click()
const homeBar = await bottoms()
const covering = await page.evaluate(() => Math.round(document.activeElement.getBoundingClientRect().top + document.querySelector("[data-panel='setup'] .sheet-foot").getBoundingClientRect().height))
await iosKeyboard(covering)
const keyboard = await bottoms()
await iosKeyboard(covering, 120)
const shifted = await bottoms()
check(shifted.seen && shifted.panel === covering + 120, "the drawer follows the visible area when the keyboard also pans the page", JSON.stringify(shifted))
await shot("setup-keyboard")
await iosKeyboard(null)
const homeScreen = await page.evaluate(async () => {
  const shorter = window.innerHeight - 47
  const page = document.documentElement
  Object.defineProperty(window, "innerHeight", { configurable: true, get: () => shorter })
  Object.defineProperty(page, "clientHeight", { configurable: true, get: () => shorter })
  Object.defineProperty(visualViewport, "height", { configurable: true, get: () => shorter })
  visualViewport.dispatchEvent(new Event("resize"))
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
  const pad = (selector) => getComputedStyle(document.querySelector(selector)).paddingBottom
  const found = { foot: pad("[data-panel='setup'] .sheet-foot"), composer: pad(".composer") }
  Object.defineProperty(window, "innerHeight", window.realInnerHeight)
  delete page.clientHeight
  delete visualViewport.height
  visualViewport.dispatchEvent(new Event("resize"))
  return found
})
await cdp.send("Emulation.setSafeAreaInsetsOverride", { insets: {} })
check(homeBar.foot === "46px" && homeBar.composer === "43.6px" && homeBar.panel === 844, "the pinned button and the composer keep clear of the iPhone home bar", JSON.stringify(homeBar))
check(keyboard.field === "Password" && keyboard.seen && keyboard.panel === covering, "when the iPhone keyboard comes up, the field being typed in moves into view above the pinned button", JSON.stringify({ ...keyboard, covering }))
check(homeScreen.foot === "46px" && homeScreen.composer === "43.6px", "on the Home Screen, where the app is shorter than the screen, the bottom still keeps clear of the home bar", JSON.stringify(homeScreen))
check(keyboard.foot === "12px" && keyboard.composer === "9.6px", "with the keyboard up, the pinned button and the composer sit right on the keyboard, with no room left for the hidden home bar", JSON.stringify(keyboard))
await page.getByRole("button", { name: "Close", exact: true }).click()
await setup.waitFor({ state: "detached" })

const settings = await openSettings(page, "uploads")
await settings.getByRole("button", { name: "Add a destination" }).tap()
await settle()
await fieldsZoomFree("in the destination editor")
const key = settings.getByLabel("Upload-only API key")
await key.fill("fixture-key")
const keyMasked = await key.evaluate(field => field.type === "text" && field.autocomplete === "off" &&
  field.form.autocomplete === "off" && field.hasAttribute("data-1p-ignore") &&
  getComputedStyle(field).getPropertyValue("-webkit-text-security") === "disc")
check(keyMasked, "the destination key is masked and opts out of password managers like a network key")
for (const label of ["Upload URL", "Public file URL", "Upload-only API key"]) {
  const field = settings.getByLabel(label, { exact: true })
  await field.evaluate(input => input.focus({ preventScroll: true }))
  await iosKeyboard(360, 60)
  await settle()
  const position = await field.evaluate(input => {
    const body = input.closest(".sheet-body").getBoundingClientRect()
    const rect = input.closest(".form-field").getBoundingClientRect()
    return { top: rect.top, bottom: rect.bottom, start: body.top, end: body.bottom, focused: document.activeElement === input, page: window.scrollY }
  })
  check(position.focused && position.page === 0 && position.start >= 60 && position.end <= 420 &&
    position.top >= position.start && position.bottom <= position.end, label + " and its help stay above the phone keyboard", JSON.stringify(position))
}
const save = await settings.getByRole("button", { name: "Save", exact: true }).boundingBox()
check(save.y >= 60 && save.y + save.height <= 420, "Save stays above the keyboard when entering the key", JSON.stringify(save))
await iosKeyboard(null)
await dismissPanel(page, "settings")

await page.setViewportSize({ width: 375, height: 667 })
if ((await page.locator(".panes[data-shown='start']").count()) === 0) {
  await page.getByRole("button", { name: "Show networks and channels" }).tap()
  await page.waitForSelector(".panes[data-shown='start']")
}
await page.locator(".pane-side[data-pane='start'] .network-head", { hasText: "Simnet" }).first().tap()
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "Simnet" && document.querySelector(".panes")?.dataset.shown === "chat")
const hint = await page.locator(".composer textarea").evaluate(async (field) => {
  const style = getComputedStyle(field)
  const empty = field.getBoundingClientRect().height
  const ink = document.createElement("canvas").getContext("2d")
  ink.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`
  const room = field.clientWidth - parseFloat(style.paddingInlineStart) - parseFloat(style.paddingInlineEnd)
  const needs = ink.measureText(field.placeholder).width
  field.value = "x"
  field.dispatchEvent(new Event("input", { bubbles: true }))
  await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)))
  const typed = field.getBoundingClientRect().height
  field.value = ""
  field.dispatchEvent(new Event("input", { bubbles: true }))
  return { text: field.placeholder, empty: Math.round(empty), typed: Math.round(typed), needs: Math.round(needs), room: Math.round(room) }
})
check(hint.empty === hint.typed, "on a 375 pixel phone, the empty command box is one line tall, like a box with one letter in it", JSON.stringify(hint))
check(hint.needs <= hint.room, "the command box hint fits on one line without being cut off", JSON.stringify(hint))
await page.setViewportSize({ width: 320, height: 568 })
const tiny = await page.locator(".composer textarea").evaluate(async (field) => {
  await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)))
  const empty = Math.round(field.getBoundingClientRect().height)
  field.value = "x"
  field.dispatchEvent(new Event("input", { bubbles: true }))
  await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)))
  const typed = Math.round(field.getBoundingClientRect().height)
  field.value = ""
  field.dispatchEvent(new Event("input", { bubbles: true }))
  return { empty, typed }
})
check(tiny.empty === tiny.typed, "on a 320 pixel phone, a hint too long for the box is cut short instead of making the box taller", JSON.stringify(tiny))
await page.setViewportSize({ width: 390, height: 844 })

const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR"))
check(real.length === 0, "no console errors", real.join(" | "))
await browser.close()
console.log(failures.length === 0 ? "phone check passed" : `phone check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
