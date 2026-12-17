import assert from "node:assert/strict"
import { setTimeout as pause } from "node:timers/promises"

import { baseUrl, openPage, owner } from "./browser.mjs"

async function discovery(online) {
  const issuer = process.env.BLABBRR__OIDC_ISSUER
  assert(/^http:\/\/127\.0\.0\.1:\d+$/.test(issuer))
  assert.equal((await fetch(issuer + "/discovery?online=" + online, { method: "PUT" })).status, 204)
}

const site = new URL(".", baseUrl)
const action = "Sign in with OpenID Connect"
const opened = []
async function device(name, remember) {
  const device = await openPage(undefined, { serviceWorkers: "allow" }, { ready: "form.gate-card", signedIn: false })
  opened.push(device.browser)
  const { page, context } = device
  const login = page.getByRole("button", { name: action })
  if (!remember) {
    await login.click()
    await page.getByRole("link", { name: "Cancel" }).click()
    await page.locator(".form-error[data-shown]").waitFor()
    assert.equal((await context.request.get(new URL("api/auth/me", site).href)).status(), 401)
    assert.equal(await page.locator(".composer").count(), 0)
    await page.reload()
    await login.waitFor()
    assert.equal(await page.locator(".form-error[data-shown]").count(), 0)
    await page.getByRole("checkbox").click()
  }
  await login.click()
  await page.getByRole("link", { name }).click()
  await page.locator(".row[data-row]").first().waitFor()
  const cookie = (await context.cookies()).find(c => c.name === "snug_user_session")
  assert(cookie?.httpOnly && (remember ? cookie.expires > Date.now() / 1000 : cookie.expires === -1))
  assert.equal((await (await context.request.get(new URL("api/auth/me", site).href)).json()).username, owner.username)
  return page
}

try {
  const first = await device("Ada", true)
  const line = "Checking the shared history"
  await first.locator(".composer textarea").fill(line)
  await first.locator(".composer textarea").press("Enter")
  await first.locator(".row[data-row]").filter({ hasText: line }).first().waitFor()
  const second = await device("Bryn", false)
  const shared = second.locator(".row[data-row]").filter({ hasText: line }).first()
  await shared.waitFor()
  await first.getByRole("button", { name: "Settings", exact: true }).click()
  await first.locator(".settings-nav button[data-section='account']").click()
  const account = first.locator('.settings-section[data-section="account"]')
  assert.match(await account.textContent(), /OpenID Connect/)
  assert.equal(await account.locator('input[type="password"]').count(), 0)
  await first.getByRole("button", { name: "Sign out" }).click()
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
  console.log("oidc check passed")
} finally {
  await Promise.all(opened.map(browser => browser.close()))
}
