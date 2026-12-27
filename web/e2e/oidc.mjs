import assert from "node:assert/strict"
import { setTimeout as pause } from "node:timers/promises"

import { baseUrl, openPage, owner, replyKey, writeHeaders } from "./browser.mjs"
import { workerOf } from "./push.mjs"

async function discovery(online) {
  const issuer = process.env.BLABBRR__OIDC_ISSUER
  assert(/^http:\/\/127\.0\.0\.1:\d+$/.test(issuer))
  assert.equal((await fetch(issuer + "/discovery?online=" + online, { method: "PUT" })).status, 204)
}

const site = new URL(".", process.env.BLABBRR__ACCOUNT_URL ?? baseUrl)
const automatic = process.argv.includes("--auto")
const action = "Sign in with OpenID Connect"
const opened = []
async function device(name, { remember, cancelFirst, target }) {
  const url = target ? new URL("?" + new URLSearchParams(target), site).href : site.href
  const device = await openPage(undefined, { serviceWorkers: "allow", permissions: ["notifications"] }, { url, ready: automatic ? 'a:text("Cancel")' : "form.gate-card", signedIn: false })
  opened.push(device.browser)
  const { page, context } = device
  const login = page.getByRole("button", { name: action })
  const checkbox = page.getByRole("checkbox")
  if (cancelFirst) {
    if (!automatic) {
      await checkbox.click()
      await login.click()
    }
    assert.equal(new URL(page.url()).searchParams.get("redirect_uri"), new URL("api/auth/oidc/callback", site).href)
    await page.getByRole("link", { name: "Cancel" }).click()
    await page.locator(".form-error[data-shown]").waitFor()
    assert.equal((await context.request.get(new URL("api/auth/me", site).href)).status(), 401)
    assert.equal(await page.locator(".composer").count(), 0)
    assert.equal(await checkbox.isChecked(), false)
    assert.equal(page.url(), url)
    await page.reload()
    await login.waitFor()
    assert.equal(await page.locator(".form-error[data-shown]").count(), 0)
    assert.equal(await checkbox.isChecked(), false)
    if (remember) await checkbox.click()
  }
  if (!automatic || cancelFirst) await login.click()
  await page.getByRole("link", { name }).click()
  if (target) {
    await page.locator(`.row[data-row="m${target.message}"][data-flash]`).waitFor()
    assert.equal(await page.evaluate(() => Number(localStorage.getItem("snug.lastRoom"))), target.buffer)
    await page.waitForURL(site.href)
  } else await page.locator(".row[data-row]").first().waitFor()
  const cookie = (await context.cookies()).find(c => c.name === "snug_user_session")
  assert(cookie?.httpOnly && cookie.path === site.pathname)
  if (remember) assert(Math.abs(cookie.expires - Date.now() / 1000 - 30 * 86400) < 60)
  else assert.equal(cookie.expires, -1)
  const account = await (await context.request.get(new URL("api/auth/me", site).href)).json()
  assert.equal(account.username, owner.username)
  assert.equal(account.method, "oidc")
  return page
}

async function recover(page, target) {
  const draft = page.locator(".composer textarea")
  await draft.press(replyKey("Up"))
  await draft.fill("unfinished reply")
  const reply = page.locator(".reply-bar-target")
  const original = await reply.textContent()
  const quote = page.locator(".reply-bar-quote").getByText("Quote", { exact: true })
  await quote.click()
  const worker = await workerOf(page.context(), page, site.origin)
  const { session } = await (await page.request.get(new URL("api/push", site).href)).json()
  await worker.push(JSON.stringify({ session, ...target, title: "Ada in #lounge", body: "Checking the shared history" }))
  assert.equal((await worker.shown()).data.message, target.message)
  assert.equal((await page.request.post(new URL("api/auth/logout", site).href, { headers: writeHeaders })).status(), 204)
  await page.evaluate(() => window.dispatchEvent(new Event("online")))
  const login = page.getByRole("button", { name: action })
  await login.waitFor()
  await worker.tap()
  await page.waitForURL(new URL("?" + new URLSearchParams(target), site).href, { timeout: 5000 })
  for (const name of ["Cancel", "Bryn"]) {
    const next = page.context().waitForEvent("page", { timeout: 5000 })
    await login.click()
    const tab = await next
    await tab.getByRole("link", { name }).waitFor()
    assert.equal(await tab.evaluate(() => window.opener), null)
    const closed = tab.waitForEvent("close", { timeout: 10000 })
    await tab.getByRole("link", { name }).click()
    await closed
    if (name === "Cancel") {
      await page.locator(".form-error[data-shown]").waitFor()
      assert.equal((await page.request.get(new URL("api/auth/me", site).href)).status(), 401)
    }
  }
  await page.locator(`.row[data-row="m${target.message}"][data-flash]`).waitFor()
  assert.equal(await draft.inputValue(), "unfinished reply")
  assert.equal(await reply.textContent(), original)
  assert.equal(await quote.getAttribute("aria-checked"), "true")
  assert.equal((await (await page.request.get(new URL("api/auth/me", site).href)).json()).method, "oidc")
}

try {
  const first = await device("Ada", { remember: true, cancelFirst: automatic })
  const line = "Checking the shared history"
  await first.locator(".composer textarea").fill(line)
  await first.locator(".composer textarea").press("Enter")
  await first.locator(".row[data-row]").filter({ hasText: line }).first().waitFor()
  const target = await first.evaluate(async () => {
    const active = Number(localStorage.getItem("snug.lastRoom"))
    const { hits } = await (await fetch("api/search?q=the&limit=100")).json()
    const hit = hits.find(entry => entry.buffer !== active)
    return { buffer: hit.buffer, message: hit.id }
  })
  const second = await device("Bryn", { remember: false, cancelFirst: !automatic, target })
  const sent = await first.locator(".row[data-row]").filter({ hasText: line }).first().getAttribute("data-row")
  const destination = { buffer: await first.evaluate(() => Number(localStorage.getItem("snug.lastRoom"))), message: Number(sent.slice(1)) }
  await second.goto(new URL("?" + new URLSearchParams(destination), site).href)
  const shared = second.locator(".row[data-row]").filter({ hasText: line }).first()
  await shared.waitFor()
  await first.getByRole("button", { name: "Settings", exact: true }).click()
  await first.locator(".settings-nav button[data-section='account']").click()
  const account = first.locator('.settings-section[data-section="account"]')
  assert.match(await account.textContent(), /OpenID Connect/)
  assert.equal(await account.locator('input[type="password"]').count(), 0)
  await first.getByRole("button", { name: "Sign out" }).click()
  await first.getByRole("button", { name: action }).waitFor()
  await first.reload()
  await first.getByRole("button", { name: action }).waitFor()
  await discovery(false)
  await first.getByRole("button", { name: action }).click()
  await first.getByText("OpenID Connect is unavailable.", { exact: true }).waitFor()
  const during = "IRC history during discovery outage"
  await second.locator(".composer textarea").fill(during)
  await second.locator(".composer textarea").press("Enter")
  const recorded = second.locator(".row[data-row]").filter({ hasText: during }).first()
  await recorded.waitFor()
  await second.reload()
  await shared.waitFor()
  await recorded.waitFor()
  await discovery(true)
  const deadline = Date.now() + 15000
  while (!(await (await first.request.get(new URL("api/auth/check-setup", site).href)).json()).oidcAvailable) {
    assert(Date.now() < deadline, "background discovery did not recover")
    await pause(100)
  }
  await first.getByRole("button", { name: "Try again" }).click()
  const login = first.getByRole("button", { name: action })
  await login.waitFor()
  assert.equal(await first.locator(".form-error[data-shown]").count(), 0)
  await login.click()
  await first.getByRole("link", { name: "Ada" }).click()
  await first.locator(".row[data-row]").filter({ hasText: during }).first().waitFor()
  await recover(second, destination)
  console.log(automatic ? "oidc --auto check passed" : "oidc check passed")
} finally {
  await Promise.all(opened.map(browser => browser.close()))
}
