import { activeWorker, baseUrl, demoNick, openPage, openSettings, owner } from "./browser.mjs"
import { makePhone, workerOf } from "./push.mjs"
import { visitLounge } from "./visitor.mjs"

const failures = []
const check = (ok, name, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(name)
  }
}

const origin = new URL(baseUrl).origin
const phone = makePhone("https://127.0.0.1:0/e2e-device")
const { browser, context, page, problems } = await openPage(undefined, { serviceWorkers: "allow", permissions: ["notifications"] }, { prepare: phone.install })

async function delayedReply(pattern, response, submit, whileWaiting) {
  const reply = Promise.withResolvers()
  await page.route(pattern, async route => {
    await reply.promise
    await route.fulfill(response)
  }, { times: 1 })
  try {
    await Promise.all([page.waitForRequest(pattern), submit()])
    await whileWaiting()
  } finally {
    reply.resolve()
  }
}

async function lateFailure(message) {
  const toast = page.locator("[data-sonner-toast]", { hasText: message })
  const shown = await toast.waitFor({ timeout: 3000 }).then(() => true, () => false)
  check(shown, "the dismissed form reports its failure", message)
}

async function lateSettings(tapHere) {
  const account = await openSettings(page, "account")
  await account.getByLabel("Current password").fill("fixture current")
  await account.getByLabel("New password", { exact: true }).fill("fixture replacement")
  await account.getByLabel("New password again").fill("fixture replacement")
  const change = account.getByRole("button", { name: "Change password" })
  const password = "The password change was refused"
  await delayedReply("**/api/auth/password", { status: 503, json: { error: password } }, () => change.click(), () => tapHere("settings"))
  await lateFailure(password)

  const signedIn = await openSettings(page, "account")
  const signOut = signedIn.getByRole("button", { name: "Sign out" })
  const staying = "This device is still signed in"
  await delayedReply("**/api/auth/logout", { status: 503, json: { error: staying } }, () => signOut.click(), () => tapHere("settings"))
  await lateFailure(staying)

  const settings = await openSettings(page, "notifications")
  const words = settings.locator(".pings-add input:enabled")
  await words.fill("test phrase")
  const failed = "Your mention words did not change"
  await delayedReply("**/api/mention-words", { status: 503, json: { error: failed } }, () => words.press("Enter"), () => tapHere("settings"))
  await lateFailure(failed)
}

async function lateNetworkSave(tapHere, rejected) {
  const panel = page.locator("[data-panel=edit-network][data-state=open]")
  const field = panel.getByLabel("Nick", { exact: true })
  const edit = async () => {
    await page.locator(".network-head").hover()
    await page.locator(".network-menu").click()
    await page.getByRole("menuitem", { name: "Edit network" }).click()
    await field.waitFor()
  }
  await edit()
  const saved = { id: 1, name: "Updated network", phase: "ready", nick: await field.inputValue(), revision: 1000 }
  const failure = "The network was not saved"
  const response = rejected ? { status: 503, json: { error: failure } } : { json: saved }
  const save = panel.getByRole("button", { name: "Save", exact: true })
  await delayedReply("**/api/networks/1", response, () => save.click(), async () => {
    await tapHere("edit-network")
    await edit()
    await field.fill("unsaved")
  })
  if (rejected) await lateFailure(failure)
  else await page.locator(".network-name", { hasText: saved.name }).waitFor()
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
  check(await field.isVisible() && await field.inputValue() === "unsaved", `a late ${rejected ? "failure" : "save"} leaves the reopened network editor and its draft intact`)
  if (await field.isVisible()) await panel.getByRole("button", { name: "Close" }).click()
}

async function collect(peer, standalone = false) {
  return peer.evaluate(standalone => new Promise(resolve => {
    const { port1, port2 } = new MessageChannel()
    const timer = setTimeout(() => resolve("no answer"), 2000)
    port1.onmessage = ({ data }) => {
      clearTimeout(timer)
      port1.close()
      resolve(data)
    }
    navigator.serviceWorker.controller.postMessage({ type: "snug-listening", standalone }, [port2])
  }), standalone)
}

async function focusBeforeTap(guest, visitor, current, worker, note, landed) {
  const active = page.locator(".sidebar .room[aria-current=page]")
  const unread = page.locator(".sidebar .room[aria-current=page][data-unread]")
  const backgroundMessage = async text => {
    await page.evaluate(() => {
      Object.defineProperty(document, "hasFocus", { configurable: true, value: () => false })
      window.dispatchEvent(new Event("blur"))
    })
    guest.send("PRIVMSG #lounge :" + text)
    const row = await page.locator(".row", { hasText: text }).getAttribute("data-row")
    await unread.waitFor()
    await page.waitForFunction(() => document.querySelector(".scroller").scrollTop === 0 && !document.hidden)
    return Number(row.slice(1))
  }
  const normal = await backgroundMessage(visitor + " while in the background")
  const readUrl = `/buffers/${current.buffer}/read`
  const reads = []
  const read = request => {
    if (request.url().endsWith(readUrl)) reads.push(request.postDataJSON().upTo)
  }
  page.on("request", read)
  const replied = await page.evaluate(async () => {
    const controller = navigator.serviceWorker.controller
    const post = controller.postMessage.bind(controller)
    const response = Promise.withResolvers()
    controller.postMessage = (data, ports) => {
      if (data !== "snug-listening" || !ports?.length) return post(data, ports)
      const { port1, port2 } = new MessageChannel()
      port1.onmessage = event => {
        ports[0].postMessage(event.data)
        port1.close()
        ports[0].close()
        response.resolve(true)
      }
      post(data, [port2])
    }
    Object.defineProperty(document, "hasFocus", { configurable: true, value: () => true })
    window.dispatchEvent(new Event("focus"))
    Object.defineProperty(document, "hasFocus", { configurable: true, value: () => false })
    window.dispatchEvent(new Event("blur"))
    delete controller.postMessage
    return Promise.race([response.promise, new Promise(resolve => setTimeout(() => resolve(false), 2000))])
  })
  await page.waitForTimeout(500)
  check(replied && await unread.isVisible() && !reads.some(id => id >= normal), "a late worker response cannot mark a window read after it loses focus")
  const marked = page.waitForRequest(request => request.url().endsWith(readUrl) && request.postDataJSON().upTo >= normal)
  await page.evaluate(() => {
    Object.defineProperty(document, "hasFocus", { configurable: true, value: () => true })
    window.dispatchEvent(new Event("focus"))
  })
  await marked
  check(await active.getAttribute("data-unread") === null, "ordinary focus marks the latest line read")
  const last = await backgroundMessage(visitor + " after the mention")
  await page.evaluate(() => { window.focusBeforeTap = true })
  reads.length = 0
  await worker.push(JSON.stringify({ ...note, ...current }))
  await worker.tap()
  await landed("the mention opens even when focus reaches the app before the tap", current)
  await page.locator(".row[data-flash]").waitFor({ state: "detached" })
  page.off("request", read)
  const beforeTap = await page.evaluate(() => window.beforeTap)
  check(beforeTap?.unread && beforeTap.focus && await active.getAttribute("data-unread") !== null && !reads.some(id => id >= last),
    "returning focus leaves messages after the mention unread", JSON.stringify({ last, reads, beforeTap }))
}

async function beforeSnapshot(reconnect, act) {
  const stream = Promise.withResolvers()
  const requested = page.waitForRequest("**/api/events**", { timeout: 10_000 })
  await page.route("**/api/events**", async route => {
    await stream.promise
    await route.continue()
  }, { times: 1 })
  try {
    await Promise.all([requested, reconnect()])
    return await act()
  } finally {
    stream.resolve()
  }
}

try {
  const manifest = await page.evaluate(async () => {
    const link = document.querySelector('link[rel="manifest"]')
    if (link === null) {
      return null
    }
    const answer = await fetch(link.href)
    return { type: answer.headers.get("content-type"), body: await answer.json() }
  })
  check(manifest !== null && manifest.body.name === "blabbrr" && manifest.body.short_name === "blabbrr" && manifest.body.display === "standalone" && manifest.body.start_url !== undefined, "the page names an app manifest that opens blabbrr in its own window", JSON.stringify(manifest?.body.display))
  check((await page.title()) === "blabbrr" && (await page.locator('meta[name="apple-mobile-web-app-title"]').getAttribute("content")) === "blabbrr", "the browser tab and the iPhone home screen use blabbrr")
  const icons = await page.evaluate(async (list) => {
    const sizes = []
    for (const icon of list) {
      const answer = await fetch(new URL(icon.src, document.baseURI))
      const type = answer.headers.get("content-type") ?? ""
      if (!answer.ok || !type.startsWith("image/png")) {
        sizes.push({ src: icon.src, sizes: icon.sizes, purpose: icon.purpose, loaded: answer.ok && type.startsWith("image/svg") ? "svg" : null })
        continue
      }
      const bitmap = await createImageBitmap(await answer.blob())
      sizes.push({ src: icon.src, sizes: icon.sizes, purpose: icon.purpose, loaded: `${bitmap.width}x${bitmap.height}` })
    }
    return sizes
  }, manifest?.body.icons ?? [])
  const honest = icons.filter((icon) => icon.loaded === icon.sizes)
  check(
    honest.some((icon) => icon.sizes === "192x192") && honest.some((icon) => icon.sizes === "512x512" && icon.purpose === "any") && honest.some((icon) => icon.sizes === "512x512" && icon.purpose === "maskable"),
    "the manifest has PNG icons of 192 and 512 pixels and a maskable one, each of the size it claims",
    icons.map((icon) => `${icon.src} ${icon.loaded}`).join(", "),
  )
  const touchIcon = await page.evaluate(async () => {
    const link = document.querySelector('link[rel="apple-touch-icon"]')
    if (link === null) {
      return null
    }
    const answer = await fetch(link.href)
    if (!answer.ok || !(answer.headers.get("content-type") ?? "").startsWith("image/png")) {
      return "not a PNG"
    }
    const bitmap = await createImageBitmap(await answer.blob())
    return `${bitmap.width}x${bitmap.height}`
  })
  const statusBar = await page.evaluate(() => document.querySelector('meta[name="apple-mobile-web-app-status-bar-style"]')?.content ?? null)
  check(statusBar !== "black-translucent", "the installed iPhone app starts below the status bar, so iOS does not blur the top of the app", String(statusBar))
  check(touchIcon === "180x180", "the iPhone home screen icon is a 180 pixel PNG", String(touchIcon))

  await activeWorker(page)
  await page.reload()
  await page.waitForSelector(".row[data-row]")
  check(await page.evaluate(() => navigator.serviceWorker.controller !== null), "the service worker installs and takes over the page")

  const sheet = await page.evaluate(async () => {
    const address = new URL("themes/napster.css", document.baseURI).href
    await (await caches.open("themes")).put(address, new Response("/* saved before the themes shared a font */", { headers: { "Content-Type": "text/css" } }))
    return (await fetch(address)).text()
  })
  check(sheet.includes("--font-brand"), "the new service worker ignores a theme file that an older version saved", sheet.slice(0, 60))

  const shared = await page.evaluate(async () => {
    const answer = await fetch("api/uploads?name=note", { method: "POST", headers: { "X-Requested-With": "blabbrr" }, body: "kept on the server" })
    return new URL((await answer.json()).url, document.baseURI).href
  })
  const viewer = await context.newPage()
  await viewer.goto(shared)
  const opened = await viewer.locator("body").textContent()
  for (const path of ["/uploads", "/uploads/", "/uploads/missing", "/uploads/extra/path/segments"]) {
    const response = await viewer.goto(origin + path)
    check(response.status() === 404 && !response.request().redirectedFrom(), "upload paths never fall back to chat", path)
  }
  await viewer.close()
  await page.reload()
  await page.waitForSelector(".row[data-row]")
  await page.waitForFunction(async () => (await (await caches.open("pages")).keys()).length > 0, null, { timeout: 10_000 })
  const kept = await page.evaluate(async () => (await (await caches.open("pages")).keys()).map((request) => new URL(request.url).pathname))
  check(
    opened === "kept on the server" && kept.includes("/") && !kept.some((path) => path.startsWith("/uploads")),
    "an uploaded file opened from the installed app is not stored with the app's pages",
    JSON.stringify(kept),
  )

  const appPage = (url) => url.origin === origin && url.pathname === "/"
  await context.route(appPage, async (route) => {
    const answer = await route.fetch({ maxRedirects: 0 })
    const body = (await answer.text()).replace("<title>blabbrr</title>", '<meta name="blabbrr-deploy" content="newer" /><title>blabbrr</title>')
    await route.fulfill({ response: answer, body })
  })
  await page.reload()
  await page.waitForSelector(".row[data-row]")
  const fresh = await page.evaluate(() => document.querySelector('meta[name="blabbrr-deploy"]')?.content ?? null)
  await context.unroute(appPage)
  check(fresh === "newer", "a reload of the installed app shows the newest page from the server, so a new version and its head tags reach the phone at once", String(fresh))

  const cdp = await context.newCDPSession(page)
  const verdict = await cdp.send("Page.getInstallabilityErrors")
  const blocking = verdict.installabilityErrors.map((entry) => entry.errorId).filter((id) => id !== "in-incognito")
  check(blocking.length === 0, "Chrome finds nothing that stops an install", blocking.join(", "))

  await context.setOffline(true)
  const missing = await context.newPage()
  for (const path of ["/uploads", "/uploads/a/b/c", "/%75ploads/unknown"]) {
    const response = await missing.goto(origin + path).catch(() => null)
    check(!response?.ok(), "offline upload navigation never opens the cached app", path)
  }
  await missing.close()
  await page.reload()
  const offlineShell = await page
    .waitForSelector(".gate-card", { timeout: 10_000 })
    .then(() => true)
    .catch(() => false)
  check(offlineShell && (await page.title()) === "blabbrr", "with no connection the app still opens and says that the server did not answer")
  await context.setOffline(false)
  await page.getByRole("button", { name: "Try again" }).click()
  await page.waitForSelector(".row[data-row]", { timeout: 15_000 })
  check(true, "Try again brings the chat back once the connection is there")

  await openSettings(page, "notifications")
  await page.waitForSelector("[data-panel='settings'] .alerts[data-standing='off']")
  check(true, "the notifications panel starts with this device off")
  const notify = page.getByRole("button", { name: "Notify me on this device" })
  const key = new URL("api/push", baseUrl).href
  const held = Promise.withResolvers()
  await page.route(key, (route) => held.promise.then(() => route.continue()), { times: 1 })
  const requested = page.waitForRequest(key)
  await notify.click()
  await requested
  try {
    await page.keyboard.press("Escape")
    await page.locator("[data-panel='settings']").waitFor({ state: "detached" })
    await openSettings(page, "notifications")
    const pending = page.locator(".alerts[data-standing='off'][aria-busy='true']").getByRole("button", { name: "Turning on" })
    await pending.waitFor({ timeout: 3000 })
    check(await pending.isDisabled(), "reopening notifications keeps the pending request busy")
  } finally {
    held.resolve()
  }
  await page.waitForSelector("[data-panel='settings'] .alerts[data-standing='on']", { timeout: 10_000 })
  check(await page.getByRole("button", { name: "Stop notifying this device" }).isVisible(), "turning it on subscribes the device and the server takes it")
  await page.keyboard.press("Escape")
  await page.reload()
  await page.waitForSelector(".row[data-row]")
  await openSettings(page, "notifications")
  await page.waitForSelector("[data-panel='settings'] .alerts[data-standing='on']", { timeout: 10_000 })
  check(true, "the device is still on after a reload")

  const target = await page.evaluate(async () => {
    const active = Number(localStorage.getItem("snug.lastRoom"))
    const answer = await (await fetch("/api/search?q=the&limit=40")).json()
    const hit = answer.hits.find(entry => entry.buffer !== active)
    if (!hit) return null
    const recent = await (await fetch("/api/buffers/" + hit.buffer + "/messages?limit=200")).json()
    const older = recent.messages.slice(0, -100).find(message => message.kind === "message")
    return older ? { buffer: hit.buffer, message: older.id } : null
  })
  check(target !== null, "an old message that is not on screen was found to notify about")
  if (target !== null) {
    const worker = await workerOf(context, page, origin)
    const { session } = await (await context.request.get(key)).json()
    const note = { session, title: "mossy in #lounge", body: "silt: the upload is done", buffer: target.buffer, kind: "channel", message: target.message }
    const landed = async (label, destination = target) => {
      const visible = await page.waitForFunction(({ buffer, message }) => {
        const row = document.querySelector(`.row[data-row="m${message}"][data-flash]`)
        if (!row || row.closest("[inert]") || document.querySelector("[data-panel]:is([role=dialog], [role=alertdialog]), .panes:not([data-shown=chat])")) return false
        const { left, top, width, height } = row.getBoundingClientRect()
        return Number(localStorage.getItem("snug.lastRoom")) === buffer &&
          row.contains(document.elementFromPoint(left + width / 2, top + height / 2))
      }, destination, { timeout: 10_000 }).then(() => true, () => false)
      const left = await worker.left()
      check(visible && left === 0, label, `message ${destination.message}, ${left} notifications left`)
    }
    await worker.push(JSON.stringify({ ...note, kind: "thread" }))
    check(await worker.left() === 0, "a push for a kind of conversation this client does not know shows no notification")
    await worker.push(JSON.stringify(note))
    const shown = await worker.shown()
    check(
      shown !== null && shown.title === note.title && shown.body === note.body && shown.tag === `buffer-${target.buffer}` && shown.data.message === target.message,
      "a push shows a notification with the nick, the channel and the line",
      JSON.stringify(shown),
    )
    await worker.tap()
    await landed("a notification closes Settings and shows the highlighted line in the other room")
    await page.setViewportSize({ width: 390, height: 844 })
    await page.locator(".panes[data-shown=chat]").waitFor()
    await page.getByRole("button", { name: "Show networks and channels" }).click()
    await page.locator(".panes[data-shown=start]").waitFor()
    await page.locator(".row[data-flash]").waitFor({ state: "detached" })
    await worker.push(JSON.stringify(note))
    await worker.tap()
    await landed("a phone notification returns from Channels and highlights the same line again")

    await beforeSnapshot(() => page.reload(), async () => {
      await worker.push(JSON.stringify({ ...note, message: target.message - 1 }))
      await worker.tap()
      await worker.push(JSON.stringify(note))
      await worker.tap()
    })
    await landed("the latest tap during startup waits for the room list")

    await beforeSnapshot(() => page.reload(), async () => {
      await worker.push(JSON.stringify(note))
      await worker.tap()
      await page.reload()
    })
    await landed("the tap survives a reload after receipt but before the room list")
    const around = url => url.pathname.endsWith("/buffers/" + target.buffer + "/messages") && url.searchParams.get("around") === String(target.message)
    const clean = () => {
      const query = new URL(page.url()).searchParams
      return !query.has("buffer") && !query.has("message")
    }
    check(clean(), "the URL clears when the highlighted message is in view")
    const arrivals = []
    const observe = request => { if (around(new URL(request.url()))) arrivals.push(request.url()) }
    page.on("request", observe)
    await page.reload()
    await page.locator(".row[data-row]").first().waitFor()
    check(arrivals.length === 0 && await page.locator(".row[data-flash]").count() === 0, "a reload after arrival does not replay the tap")
    page.off("request", observe)

    const held = Promise.withResolvers()
    await page.route(around, async route => {
      await held.promise
      await route.abort()
    }, { times: 1 })
    try {
      await worker.push(JSON.stringify(note))
      const requested = page.waitForRequest(request => around(new URL(request.url())), { timeout: 5000 })
      await Promise.all([requested, worker.tap()])
      const query = new URL(page.url()).searchParams
      check(Number(query.get("buffer")) === target.buffer && Number(query.get("message")) === target.message,
        "the URL still carries the tap while the message is loading")
      await page.reload()
    } finally {
      held.resolve()
    }
    await landed("the tap survives a reload while its message is loading")
    check(clean(), "the URL clears after the reloaded page reaches the message")

    for (const [kind, show] of [
      ["network menu", () => page.locator(".network-menu").first().click()],
      ["context menu", () => page.locator(".network-name").first().click({ button: "right" })],
    ]) {
      await page.getByRole("button", { name: "Show networks and channels" }).click()
      await page.locator(".panes[data-shown=start]").waitFor()
      await show()
      await page.getByRole("menuitem", { name: "Edit network" }).waitFor()
      await page.locator(".row[data-flash]").waitFor({ state: "detached" })
      await worker.push(JSON.stringify(note))
      await worker.tap()
      await landed(`a notification closes the ${kind} and returns control to chat`)
      const menu = page.getByRole("menu")
      check(await menu.count() === 0 && await page.evaluate(() => getComputedStyle(document.body).pointerEvents !== "none"),
        `the ${kind} cannot trap input after a tap`)
      if (await menu.count()) await page.keyboard.press("Escape")
    }

    const other = new URL("unrelated/", baseUrl)
    await context.route(other.href, (route) => route.fulfill({ contentType: "text/html", body: '<link rel="icon" href="data:,"><title>Other page</title>' }))
    const peer = await context.newPage()
    await peer.goto(other.href)
    const starting = new URL("?starting", baseUrl)
    await context.route(starting.href, async route => {
      const response = await route.fetch()
      const body = (await response.text()).replace('type="module"', 'type="delayed"')
      await route.fulfill({ response, body })
    }, { times: 2 })
    async function earlyTap(startApp) {
      await page.goto(starting.href)
      await page.evaluate(() => {
        navigator.serviceWorker.addEventListener("message", () => { window.early = true }, { once: true })
        navigator.serviceWorker.startMessages()
      })
      await worker.push(JSON.stringify(note))
      await Promise.all([worker.tap(), boot(startApp)])
    }
    async function boot(startApp) {
      await page.waitForFunction(() => window.early, undefined, { timeout: 5000 })
      await peer.evaluate(() => {
        navigator.serviceWorker.onmessage = () => { window.routed = true }
        navigator.serviceWorker.controller.postMessage("snug-listening")
      })
      await startApp()
    }
    await earlyTap(async () => {
      const sibling = new URL("?sibling", baseUrl)
      await context.route(sibling.href, route => route.fulfill({ contentType: "text/html", body: "<title>Another app window</title>" }), { times: 1 })
      await peer.goto(sibling.href)
      check(await collect(peer) === null, "another app window cannot take a tap from its live recipient")
      await peer.goto(other.href)
      await page.evaluate(async () => { await import(document.querySelector('script[type="delayed"]').src) })
    })
    await landed("a tap reaches the app even when the window opens before its scripts have run")
    await earlyTap(() => page.reload())
    await landed("a tap reaches the replacement window after a reload during startup")
    check(!await peer.evaluate(() => window.routed), "a different window cannot collect that tap")

    await worker.push(JSON.stringify(note))
    await page.goto(other.href)
    check(await page.title() === "Other page", "the app window is closed")
    await page.addInitScript(() => {
      window.taps = 0
      navigator.serviceWorker.addEventListener("message", event => {
        if (event.data?.type !== "snug-open") return
        if (!window.focusBeforeTap) {
          window.taps++
          return
        }
        window.focusBeforeTap = false
        event.stopImmediatePropagation()
        Object.defineProperty(document, "hasFocus", { configurable: true, value: () => true })
        window.dispatchEvent(new Event("focus"))
        requestAnimationFrame(() => requestAnimationFrame(() => {
          window.beforeTap = { unread: document.querySelector(".room[aria-current=page]")?.hasAttribute("data-unread"), focus: document.hasFocus() }
          navigator.serviceWorker.dispatchEvent(new MessageEvent("message", { data: event.data, source: event.source }))
          delete document.hasFocus
        }))
      })
    })
    await worker.tap(async launch => {
      const otherApp = new URL("?another", baseUrl)
      await context.route(otherApp.href, route => route.fulfill({ contentType: "text/html", body: "<title>Another app window</title>" }), { times: 1 })
      await peer.goto(otherApp.href)
      check(await collect(peer) === null, "another app tab cannot claim the tap before its launch URL opens")
      await peer.goto(other.href)
      check(launch === new URL(`?buffer=${target.buffer}&message=${target.message}`, baseUrl).href, "the worker opens the app when only an unrelated tab remains", launch)
      await page.goto(launch)
    })
    await landed("a new app window highlights the requested message")
    check(await page.evaluate(() => window.taps === 0), "the worker does not repeat a tap delivered by URL")
    check(new URL(page.url()).search === "", "reloading will not repeat the notification jump")

    await page.getByRole("button", { name: "Show networks and channels" }).click()
    await page.locator(".sidebar .room:not([aria-current])").first().click()
    await page.waitForFunction(buffer => Number(localStorage.getItem("snug.lastRoom")) !== buffer, target.buffer)
    await worker.push(JSON.stringify(note))
    await page.goto(other.href)
    await page.addInitScript(() => {
      const match = window.matchMedia.bind(window)
      window.matchMedia = query => query === "(display-mode: standalone)" ? { matches: true } : match(query)
    })
    await worker.tap(async () => {
      check(await collect(peer) === null, "an unrelated page cannot claim the cold launch")
      await page.goto(baseUrl)
    })
    await landed("a dismissed phone app that opens without URL parameters gets the tap")
    check(await page.evaluate(() => window.taps === 1), "the worker sends the missing target once")
    await worker.push(JSON.stringify(note))
    await page.goto(other.href)
    await worker.tap(async (_, bind) => {
      const launched = new URL("?launched", baseUrl)
      await context.route(launched.href, route => route.fulfill({ contentType: "text/html", body: "<title>Starting</title>" }), { times: 1 })
      await page.goto(launched.href)
      await bind(launched.href)
      const sibling = new URL("?installed", baseUrl)
      await context.route(sibling.href, route => route.fulfill({ contentType: "text/html", body: "<title>Another app window</title>" }), { times: 1 })
      await peer.goto(sibling.href)
      check(await collect(peer, true) === null, "a live cold launch keeps its tap when a second app window opens")
      await peer.goto(other.href)
      await page.goto(baseUrl)
    }, { returnClient: true })
    await landed("the replacement of a cold launch receives the tap when the first document is gone")
    check(await page.evaluate(() => window.taps === 1), "only the replacement document gets the tap")
    await peer.close()

    await page.setViewportSize({ width: 1280, height: 800 })
    await page.locator(".sidebar .room", { hasText: "#lounge" }).click()
    await page.locator(".stage-title h1", { hasText: "#lounge" }).waitFor()
    const latest = page.locator(".pill-bottom")
    if (await latest.isVisible()) await latest.click()
    await page.waitForFunction(() => document.querySelector(".scroller").scrollTop === 0 && !document.querySelector(".pill-bottom"))
    const visitor = "alert" + process.pid
    const guest = await visitLounge(page, visitor)
    try {
      const current = await page.evaluate(() => ({
        buffer: Number(localStorage.getItem("snug.lastRoom")),
        message: Number(document.querySelector(".row[data-row^=m]:not(.row-event)").dataset.row.slice(1)),
      }))
      await focusBeforeTap(guest, visitor, current, worker, note, landed)
      const tapHere = async (name) => {
        await page.locator(`[data-panel="${name}"]`).waitFor()
        await page.locator(".row[data-flash]").waitFor({ state: "detached" })
        await worker.push(JSON.stringify({ ...note, ...current }))
        await worker.tap()
        await landed(`tapping a mention closes ${name} in the same room`, current)
      }
      await page.locator(".topic-line").click()
      await tapHere("topic")
      const askToKick = async () => {
        if (!await page.locator("[data-panel=members]").isVisible()) await page.locator(".head-people").click()
        await page.getByRole("searchbox", { name: /Find someone in #lounge/ }).fill(visitor)
        await page.getByRole("button", { name: `Moderate ${visitor}` }).click()
        await page.getByRole("menuitem", { name: "Kick…" }).click()
      }
      await askToKick()
      const actions = []
      const record = (request) => {
        if (request.url().endsWith("/moderate")) actions.push(request.method())
      }
      page.on("request", record)
      await tapHere("moderate")
      page.off("request", record)
      check(actions.length === 0, "a notification dismisses the confirmation without kicking anyone")
      for (const rejected of [false, true]) {
        const earlier = rejected ? "The kick was refused" : "Earlier request finished"
        const reason = page.locator("[data-panel=moderate] input")
        const response = rejected ? { status: 503, json: { error: earlier } } : { json: { confirmed: true, note: earlier } }
        await askToKick()
        await reason.fill("First reason")
        await delayedReply("**/moderate", response, () => reason.press("Enter"), async () => {
          await tapHere("moderate")
          await askToKick()
          await reason.fill("Second reason")
        })
        if (rejected) await lateFailure(earlier)
        else await page.getByText(earlier, { exact: true }).waitFor()
        check(await reason.isVisible() && await reason.inputValue() === "Second reason", `a late ${rejected ? "refusal" : "reply"} leaves the new confirmation and its reason open`)
        if (await reason.isVisible()) await page.locator("[data-panel=moderate]").getByRole("button", { name: "Cancel" }).click()
      }
      await lateSettings(tapHere)
      const nick = await demoNick(page)
      for (const rejected of [true, false]) await lateNetworkSave(tapHere, rejected)
      const error = "The network could not be removed"
      await page.locator(".network-head").hover()
      await page.locator(".network-menu").click()
      await page.getByRole("menuitem", { name: "Remove network" }).click()
      const remove = page.locator("[data-panel=remove-network]").getByRole("button", { name: "Remove", exact: true })
      await delayedReply("**/api/networks/1", { status: 503, json: { error } }, () => remove.click(), () => tapHere("remove-network"))
      await lateFailure(error)
      const dm = await beforeSnapshot(() => page.evaluate(() => window.dispatchEvent(new Event("online"))), async () => {
        guest.send(`PRIVMSG ${nick} :${visitor} first message`)
        const { buffer, id: message } = await page.evaluate(async visitor => {
          const end = performance.now() + 10_000
          do {
            const result = await (await fetch("/api/search?q=" + visitor)).json()
            const hit = result.hits.find(entry => entry.text === visitor + " first message")
            if (hit) return hit
            await new Promise(resolve => setTimeout(resolve, 100))
          } while (performance.now() < end)
          throw new Error("The new message did not reach history")
        }, visitor)
        await worker.push(JSON.stringify({ ...note, buffer, message }))
        await worker.tap()
        return { buffer, message }
      })
      await landed("the first DM from a new sender opens after a reconnect", dm)
    } finally {
      guest.close()
    }
    await worker.push("not json")
    const fallback = await worker.shown()
    await worker.dismiss()
    check(fallback !== null && fallback.title === "blabbrr", "a push that cannot be read still shows a plain notification", JSON.stringify(fallback))

    const account = await openSettings(page, "account")
    await account.getByRole("button", { name: "Sign out" }).click()
    await page.locator(".gate-title").waitFor()
    await worker.push(JSON.stringify(note))
    check(await worker.left() === 0, "a queued push stays hidden after sign-out")
    await worker.dismiss()
    await page.evaluate(() => {
      window.permissionRequests = 0
      Notification.requestPermission = async () => { window.permissionRequests++; return "granted" }
    })
    await page.getByLabel("Username").fill(owner.username)
    await page.getByLabel("Password", { exact: true }).fill(owner.password)
    const registered = page.waitForResponse(response => response.url() === key + "/devices" && response.request().method() === "PUT", { timeout: 5000 }).catch(() => null)
    await page.getByRole("button", { name: "Sign in" }).click()
    await page.waitForSelector(".row[data-row]")
    check((await registered)?.status() === 204 && await page.evaluate(() => window.permissionRequests === 0), "sign-in registers the existing subscription without asking for permission")
    await worker.push(JSON.stringify(note))
    check(await worker.left() === 0, "a new sign-in cannot display an earlier session's push")
    await worker.dismiss()
    const renewed = await (await context.request.get(key)).json()
    await worker.push(JSON.stringify({ ...note, session: renewed.session }))
    check((await worker.shown())?.body === note.body, "a new push reaches the signed-in browser")
    await worker.dismiss()
  }

  await openSettings(page, "notifications")
  await page.getByRole("button", { name: "Stop notifying this device" }).click()
  await page.waitForSelector("[data-panel='settings'] .alerts[data-standing='off']", { timeout: 10_000 })
  check(true, "turning it off works")

  const real = problems.filter((problem) => !problem.includes("net::ERR") && !problem.includes("status of 5"))
  check(real.length === 0, "no console errors", real.slice(0, 4).join(" | "))
} catch (cause) {
  console.error(cause)
  check(false, "the run finished", cause instanceof Error ? cause.message.split("\n")[0] : String(cause))
} finally {
  await browser.close()
}
console.log(failures.length === 0 ? "pwa check passed" : `pwa check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
