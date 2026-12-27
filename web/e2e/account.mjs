import { activeWorker, openPage, owner, replyKey } from "./browser.mjs"

const site = process.env.BLABBRR__ACCOUNT_URL ?? "http://127.0.0.1:7481/irc/blabbrr/"
const base = new URL(site).pathname
let failed = false
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  failed ||= !ok
}

const outside = await fetch(new URL("/", site), { redirect: "error" })
check(outside.status === 404 && (await outside.text()).includes(`blabbrr is served at ${base}`), `the root of the host says blabbrr is served at ${base}`, String(outside.status))
const bare = await fetch(new URL(base.replace(/\/$/, ""), site), { redirect: "manual" })
check(bare.status === 301 && bare.headers.get("location") === base, `${base.replace(/\/$/, "")} sends the browser on to ${base}`, `${bare.status} ${bare.headers.get("location")}`)
const fresh = await (await fetch(new URL("api/auth/check-setup", site), { redirect: "error" })).json()
if (!fresh.setupRequired) {
  console.log(`the blabbrr at ${site} already has an account; start it on an empty data folder`)
  process.exit(1)
}

const first = await openPage({ width: 1280, height: 800 }, { serviceWorkers: "allow" }, { url: site, ready: "form.gate-card", signedIn: false })
const { page } = first
const strays = []
page.on("request", (request) => {
  const url = new URL(request.url())
  if (url.origin === new URL(site).origin && !url.pathname.startsWith(base)) {
    strays.push(url.pathname)
  }
})
await page.reload()
await page.waitForSelector("form.gate-card")
check((await page.locator(".gate-title").textContent()) === "Create your account", "a blabbrr with no account asks you to create one")

await page.getByLabel("Username").fill(owner.username)
await page.getByLabel("Password", { exact: true }).fill(owner.password)
await page.getByLabel("Password again").fill(`${owner.password}!`)
await page.getByRole("button", { name: "Create account" }).click()
const mismatch = page.locator(".form-error[data-shown]")
await mismatch.waitFor()
check((await mismatch.textContent()) === "The two passwords are not the same.", "two different passwords are caught before anything is sent", await mismatch.textContent())

await page.getByLabel("Password again").fill(owner.password)
await page.getByRole("button", { name: "Create account" }).click()
await page.waitForSelector(".row[data-row]", { timeout: 15_000 })
check(true, "creating the account opens the chat")

const cookie = (await first.context.cookies()).find((entry) => entry.name === "snug_user_session")
check(cookie !== undefined && cookie.path === base && cookie.httpOnly && cookie.sameSite === "Lax" && cookie.expires > Date.now() / 1000, `the session cookie is snug_user_session, kept, HttpOnly, SameSite=Lax and only sent under ${base}`, JSON.stringify(cookie, ["path", "httpOnly", "sameSite", "expires"]))

const worker = await activeWorker(page)
check(worker.scope === new URL(base, site).href && worker.script === new URL("sw.js", site).href, `the offline worker is installed for ${base} alone`, JSON.stringify(worker))
const manifest = await page.evaluate(async () => {
  const link = document.querySelector("link[rel='manifest']")
  const body = await (await fetch(link.href)).json()
  const icons = await Promise.all(body.icons.map(async (icon) => (await fetch(new URL(icon.src, link.href))).status))
  return { start: new URL(body.start_url, link.href).href, scope: new URL(body.scope, link.href).href, icons }
})
check(manifest.start === new URL(base, site).href && manifest.scope === manifest.start && manifest.icons.every((status) => status === 200), `the installed app opens at ${base} and finds its icons`, JSON.stringify(manifest))

await page.reload()
await page.waitForSelector(".row[data-row]", { timeout: 15_000 })
check(true, "a reload stays signed in")
check(strays.length === 0, `every request stays under ${base}`, strays.join(", "))

const second = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true }, { url: site, ready: "form.gate-card", signedIn: false })
check((await second.page.locator(".gate-title").textContent()) === "Sign in", "another device is asked to sign in, not to create a second account")
await second.page.getByLabel("Username").fill(owner.username)
await second.page.getByLabel("Password", { exact: true }).fill("not the password")
await second.page.getByRole("button", { name: "Sign in" }).click()
const wrong = second.page.locator(".form-error[data-shown]")
await wrong.waitFor()
check((await wrong.textContent())?.includes("wrong username or password") === true, "a wrong password says so and keeps the form", await wrong.textContent())
await second.page.getByLabel("Password", { exact: true }).fill(owner.password)
await second.page.getByLabel("Stay signed in on this device").click()
await second.page.getByRole("button", { name: "Sign in" }).click()
await second.page.waitForSelector(".row[data-row]", { timeout: 15_000 })
const phoneCookie = (await second.context.cookies()).find((entry) => entry.name === "snug_user_session")
check(phoneCookie !== undefined && phoneCookie.expires === -1, "without Stay signed in, the cookie ends with the browser", JSON.stringify(phoneCookie, ["expires"]))

const draft = second.page.locator(".composer textarea")
await draft.press(replyKey("Up"))
await draft.fill("unfinished reply")
const target = second.page.locator(".reply-bar-target")
const original = await target.textContent()
const quote = second.page.locator(".reply-bar-quote").getByText("Quote", { exact: true })
await quote.tap()
await page.locator(".composer textarea").fill("discard on sign out")

await page.getByRole("button", { name: "Settings", exact: true }).click()
const panel = page.locator("[data-panel='settings']")
await panel.waitFor()
await panel.locator(".settings-nav button[data-section='account']").click()
const account = panel.locator(".settings-section[data-section='account']")
await account.waitFor()
check((await account.textContent())?.includes(`signed in as ${owner.username}`) === true, "the account settings say who is signed in")
const changed = `${owner.password} two`
await account.getByLabel("Current password").fill("not the password")
await account.getByLabel("New password", { exact: true }).fill(changed)
await account.getByLabel("New password again").fill(changed)
await account.getByRole("button", { name: "Change password" }).click()
const refused = account.locator(".form-error[data-shown]")
await refused.waitFor()
check((await refused.textContent())?.includes("current password is wrong") === true, "a wrong current password is refused, and this device stays signed in", await refused.textContent())
await account.getByLabel("Current password").fill(owner.password)
let changing = true
const premature = []
page.on("request", (request) => {
  const path = new URL(request.url()).pathname
  if (changing && (path.endsWith("/api/auth/me") || path.endsWith("/api/events"))) premature.push(path)
})
await page.route("**/api/auth/password", async (route) => {
  const response = await route.fetch()
  await Promise.all([
    page.locator(".banner").filter({ hasText: "Reconnecting" }).waitFor({ state: "attached", timeout: 10_000 }),
    second.page.waitForSelector("form.gate-card", { timeout: 10_000 }),
  ])
  changing = false
  await route.fulfill({ response })
}, { times: 1 })
const resumed = page.waitForResponse("**/api/events?after=*", { timeout: 20_000 })
await account.getByRole("button", { name: "Change password" }).click()
await page.getByText("Password changed. Every other device is signed out.").waitFor()
check((await account.getByLabel("Current password").inputValue()) === "", "a changed password clears the form and says what happened")

check((await resumed).ok() && !changing && premature.length === 0, "chat resumes on the changing device after the password response", premature.join(", "))
check((await second.page.locator(".gate-title").textContent()) === "Sign in", "the other device is sent back to the sign-in form")

const signInAgain = async (client) => {
  await client.getByLabel("Username").fill(owner.username)
  await client.getByLabel("Password", { exact: true }).fill(changed)
  await client.getByRole("button", { name: "Sign in" }).click()
  await client.waitForSelector(".row[data-row]", { timeout: 15_000 })
}
await signInAgain(second.page)
check((await draft.inputValue()) === "unfinished reply", "a forced sign-in preserves the unsent draft")
check((await target.allTextContents())[0] === original && (await quote.isVisible()) && (await quote.getAttribute("aria-checked")) === "true", "a forced sign-in preserves the reply and quote mode")

await account.getByRole("button", { name: "Sign out" }).click()
await page.waitForSelector("form.gate-card")
check((await page.locator(".gate-title").textContent()) === "Sign in", "signing out shows the sign-in form")
await draft.fill("Still here after sign-out")
await draft.press("Enter")
await second.page.locator(".row[data-row]").filter({ hasText: "Still here after sign-out" }).first().waitFor()
await second.page.reload()
await second.page.locator(".row[data-row]").filter({ hasText: "Still here after sign-out" }).first().waitFor()
check(true, "the phone can send and reload chat after the other device signs out")
await signInAgain(page)
check((await page.locator(".composer textarea").inputValue()) === "", "signing out explicitly clears the draft")
await page.getByRole("button", { name: "Settings", exact: true }).click()
await panel.locator(".settings-nav button[data-section='account']").click()
await account.getByRole("button", { name: "Sign out" }).click()
await page.waitForSelector("form.gate-card")
await page.reload()
await page.waitForSelector("form.gate-card")
check(true, "after signing out, a reload still asks to sign in")
await signInAgain(page)
check(true, "the new password signs in")

const problems = [...first.problems, ...second.problems].filter((problem) => !problem.includes("401") && !problem.includes("403") && !problem.includes("Service Worker registration blocked"))
check(problems.length === 0, "no errors in the console", problems.join(" | "))
await first.browser.close()
await second.browser.close()
console.log(failed ? "account check failed" : "account check passed")
process.exit(failed ? 1 : 0)
