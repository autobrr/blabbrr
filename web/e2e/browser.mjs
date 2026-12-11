import { existsSync } from "node:fs"
import { homedir } from "node:os"
import path from "node:path"

import { chromium } from "playwright-core"

const candidates = [
  process.env.BLABBRR_CHROMIUM,
  path.join(homedir(), ".cache/ms-playwright/chromium-1254/chrome-linux64/chrome"),
  "/usr/bin/chromium",
  "/usr/bin/google-chrome",
].filter((candidate) => candidate !== undefined && candidate !== "")

export const baseUrl = process.env.BLABBRR_URL ?? "http://127.0.0.1:7478/"

export const owner = { username: process.env.BLABBRR_E2E_USER ?? "e2e", password: process.env.BLABBRR_E2E_PASSWORD ?? "correct horse battery" }

export const writeHeaders = { "Content-Type": "application/json", "X-Requested-With": "blabbrr-e2e" }

export async function signIn(context, url = baseUrl) {
  const site = new URL(".", url)
  const setup = await context.request.get(new URL("api/auth/check-setup", site).href)
  if (!setup.ok()) {
    throw new Error(`asking whether to set up answered ${setup.status()}`)
  }
  const { setupRequired } = await setup.json()
  const route = setupRequired ? "api/auth/setup" : "api/auth/login"
  const answer = await context.request.post(new URL(route, site).href, { headers: writeHeaders, data: { ...owner, rememberMe: true } })
  if (!answer.ok()) {
    throw new Error(`${route} answered ${answer.status()} ${await answer.text()}; set BLABBRR_E2E_USER and BLABBRR_E2E_PASSWORD to this blabbrr's account`)
  }
}

export async function openPage(viewport = { width: 1280, height: 800 }, options = {}, { url = baseUrl, ready = ".row[data-row]", prepare, signedIn = true } = {}) {
  const executablePath = candidates.find((candidate) => existsSync(candidate))
  if (executablePath === undefined) {
    throw new Error("no Chromium found: set BLABBRR_CHROMIUM to a Chromium or Chrome binary")
  }
  const browser = await chromium.launch({ executablePath })
  const context = await browser.newContext({ viewport, colorScheme: "dark", serviceWorkers: "block", ...options })
  if (signedIn) {
    await signIn(context, url)
  }
  if (prepare !== undefined) {
    await prepare(context)
  }
  const page = await context.newPage()
  const problems = []
  page.on("console", (message) => {
    if (message.type() === "error" || message.type() === "warning") {
      problems.push(`${message.type()}: ${message.text()}`)
    }
  })
  page.on("pageerror", (error) => problems.push(`pageerror: ${error.message}`))
  await page.goto(url)
  await page.waitForSelector(ready, { timeout: 15_000 })
  return { browser, context, page, problems }
}

export async function openSettings(page, section = null) {
  const panel = page.locator("[data-panel='settings']")
  if ((await panel.count()) === 0) {
    const gear = page.getByRole("button", { name: "Settings", exact: true })
    if (!(await gear.isVisible()) || (await gear.evaluate((button) => button.closest("[inert]") !== null))) {
      await page.click("[aria-label='Show networks and channels']")
      await page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown !== "chat")
    }
    await gear.click()
    await panel.waitFor()
  }
  if (section !== null) {
    await panel.locator(`.settings-nav button[data-section='${section}']`).click()
    await panel.locator(`.settings-section[data-section='${section}']`).waitFor()
  }
  return panel
}
