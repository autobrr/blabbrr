import { createServer, request as forward } from "node:http"
import { once } from "node:events"

import { activeWorker, baseUrl, openPage, openSettings } from "./browser.mjs"

const failures = []
const check = (ok, name) => {
  console.log(`${ok ? "ok  " : "FAIL"} ${name}`)
  if (!ok) failures.push(name)
}

let build = 1
let broken = false
const proxy = createServer((request, response) => {
  const { pathname } = new URL(request.url, baseUrl)
  const upstream = forward(new URL(request.url, baseUrl), { method: request.method, headers: { ...request.headers, "accept-encoding": "identity" } }, async answer => {
    if (pathname !== "/sw.js") {
      response.writeHead(answer.statusCode, answer.headers)
      answer.pipe(response)
      return
    }
    const script = Buffer.concat([...await answer.toArray(), Buffer.from(`\n// build ${build}\n${broken ? 'addEventListener("install", event => event.waitUntil(Promise.reject(Error("broken build"))))' : ""}`)])
    response.writeHead(answer.statusCode, { "content-type": answer.headers["content-type"], "cache-control": "no-cache", "content-length": script.length })
    response.end(script)
  })
  upstream.on("error", () => response.destroy())
  response.on("close", () => upstream.destroy())
  request.pipe(upstream)
})
proxy.listen(0, "127.0.0.1")
await once(proxy, "listening")
const url = `http://127.0.0.1:${proxy.address().port}/`

const { browser, context, page: writing, problems } = await openPage(undefined, { serviceWorkers: "allow" }, { url })
const composer = page => page.locator(".composer textarea")
const notice = page => page.locator("[data-sonner-toast]", { hasText: "blabbrr was updated" })
const mark = page => page.evaluate(() => { window.before = true })
const reloaded = (page, timeout) => page.waitForFunction(() => !window.before && document.querySelector(".row[data-row]"), null, { timeout }).then(() => true, () => false)
const watch = page => {
  page.on("console", message => ["error", "warning"].includes(message.type()) && problems.push(message.text()))
  page.on("pageerror", error => problems.push(error.message))
}
context.on("page", watch)
const deployBroken = async () => {
  build++
  broken = true
  await writing.evaluate(async () => {
    const registration = await navigator.serviceWorker.ready
    window.rejected = false
    registration.addEventListener("updatefound", () => {
      const { installing } = registration
      installing.addEventListener("statechange", () => { window.rejected = installing.state === "redundant" })
    }, { once: true })
    await registration.update()
  })
  await writing.waitForFunction(() => window.rejected, null, { timeout: 10_000 })
}
const stayed = page => page.evaluate(() => window.before === true)
const open = async () => {
  const page = await context.newPage()
  await page.goto(url)
  await page.waitForSelector(".row[data-row]")
  return page
}

try {
  await activeWorker(writing)
  await writing.reload()
  await writing.waitForSelector(".row[data-row]")
  const [idle, reading, sending] = [await open(), await open(), await open()]
  await idle.setViewportSize({ width: 390, height: 844 })
  await idle.locator(".panes").waitFor()
  const draft = "a long message that is not finished"
  const room = await writing.locator(".stage-title h1").textContent()
  await composer(writing).fill(draft)
  await writing.locator(".sidebar .room:not([aria-current])").first().click()
  check(await composer(writing).inputValue() === "", "the draft waits in a room that is not open")
  const typed = (await openSettings(reading, "account")).getByLabel("Current password")
  await typed.fill("half a password")
  await sending.route("**/api/buffers/*/messages", route => route.request().method() === "POST" ? route.fulfill({ status: 400, json: { error: "Not sent" } }) : route.continue())
  await composer(sending).fill("this one fails")
  await composer(sending).press("Enter")
  await sending.locator(".row", { hasText: "this one fails" }).getByRole("button", { name: "Try again" }).waitFor()
  const busy = [writing, reading, sending]
  await Promise.all([idle, ...busy].map(mark))

  build++
  const second = await open()
  check(await reloaded(idle, 15_000), "an idle phone-width tab moves to the new build by itself")
  const told = await Promise.all(busy.map(page => notice(page).waitFor({ timeout: 5_000 }).then(() => true, () => false)))
  check(told.every(Boolean), "a draft, an open dialog and a failed send each get a notice")
  check((await Promise.all(busy.map(stayed))).every(Boolean), "no tab with something to lose reloads at once")
  check(await notice(idle).count() === 0, "the reloaded tab shows no notice")
  await second.close()

  await typed.focus()
  await typed.press("End")
  await notice(reading).getByRole("button", { name: "Later" }).click({ timeout: 5_000 })
  await notice(reading).waitFor({ state: "detached", timeout: 5_000 })
  await reading.keyboard.type(" more")
  check(await typed.inputValue() === "half a password more", "Later puts the notice away and typing goes on in the dialog under it")
  await reading.keyboard.press("Escape")
  await writing.getByRole("button", { name: "Choose emoji" }).click()
  await writing.locator("[data-base]").first().waitFor()
  await notice(writing).getByRole("button", { name: "Later" }).click({ timeout: 5_000 })
  await notice(writing).waitFor({ state: "detached", timeout: 5_000 })
  check(await writing.locator("[data-base]").first().isVisible(), "Later leaves the emoji picker open")
  await writing.keyboard.press("Escape")
  const [closed] = await Promise.all([reloaded(reading, 15_000), writing.waitForTimeout(11_000)])
  check(closed, "a tab reloads once its dialog closes")
  check((await Promise.all([writing, sending].map(stayed))).every(Boolean), "a draft and a failed send wait for as long as it takes")
  await writing.locator(".sidebar .room", { hasText: room }).first().click()
  await writing.locator(".stage-title h1", { hasText: room }).waitFor()
  check(await composer(writing).inputValue() === draft, "the draft is still there after other tabs moved on")

  await Promise.all([
    notice(sending).getByRole("button", { name: "Reload" }).click({ timeout: 5_000 }),
    composer(writing).fill(""),
  ])
  const [asked, sent] = await Promise.all([reloaded(sending, 10_000), reloaded(writing, 15_000)])
  check(asked, "Reload moves the tab to the new build")
  check(sent, "a tab reloads once its draft is gone")

  await mark(reading)
  await deployBroken()
  await deployBroken()
  check(await stayed(reading), "a build that does not install reloads nothing")
  build++
  broken = false
  await writing.evaluate(async () => { await (await navigator.serviceWorker.ready).update() })
  check(await reloaded(reading, 15_000), "a tab still finds the next good build")

  const real = problems.filter(problem => !problem.includes("net::ERR") && !problem.includes("status of 400"))
  check(real.length === 0, "no console errors " + real.slice(0, 3).join(" | "))
} catch (cause) {
  console.error(cause)
  check(false, "the run finished")
} finally {
  await browser.close()
  proxy.closeAllConnections()
  proxy.close()
}
console.log(failures.length === 0 ? "updates check passed" : `updates check failed: ${failures.length}`)
