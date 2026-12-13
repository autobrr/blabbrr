import assert from "node:assert/strict"
import { openPage } from "./browser.mjs"

const { browser, page, problems } = await openPage()
await page.waitForTimeout(600)
const facts = await page.evaluate(() => {
  const box = document.querySelector(".scroller")
  return {
    title: document.querySelector(".stage-title h1")?.textContent,
    rows: document.querySelectorAll(".row").length,
    chunks: document.querySelectorAll(".chunk").length,
    scrollTop: box.scrollTop,
    scrollHeight: box.scrollHeight,
    clientHeight: box.clientHeight,
    rooms: [...document.querySelectorAll(".room")].map((room) => room.textContent),
  }
})
console.log(JSON.stringify(facts, null, 1))
if (process.argv[2] !== undefined) {
  await page.screenshot({ path: process.argv[2] })
}
for (const blocked of ["write", "read"]) {
  await page.addInitScript((operation) => {
    if (operation === "read") {
      Object.defineProperty(window, "localStorage", { configurable: true, get() { throw new DOMException("Storage blocked", "SecurityError") } })
    } else {
      Storage.prototype.setItem = () => { throw new DOMException("Storage full", "QuotaExceededError") }
    }
  }, blocked)
  await page.reload()
  await page.locator(".composer textarea").waitFor({ timeout: 5000 })
  const room = page.locator(".room:not([aria-current])").first()
  const name = await room.locator(".room-name").innerText()
  await room.click()
  await page.locator('.room[aria-current="page"] .room-name', { hasText: name }).waitFor()
  const composer = page.locator(".composer textarea")
  await composer.fill("Local draft")
  assert.equal(await composer.inputValue(), "Local draft")
}
const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
console.log(real.join("\n") || "no console problems")
await browser.close()
const passed = facts.rows > 0 && facts.rooms.length > 0 && real.length === 0
console.log(passed ? "smoke check passed" : "smoke check failed")
process.exit(passed ? 0 : 1)
