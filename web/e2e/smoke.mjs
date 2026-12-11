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
const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
console.log(real.join("\n") || "no console problems")
await browser.close()
const passed = facts.rows > 0 && facts.rooms.length > 0 && real.length === 0
console.log(passed ? "smoke check passed" : "smoke check failed")
process.exit(passed ? 0 : 1)
