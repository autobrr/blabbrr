import { openPage, writeHeaders } from "./browser.mjs"

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const long = "#achannelnamethatgoesonandonandonwithoutanyendinsight"
const layouts = [
  ["desktop", { width: 1280, height: 800 }, {}],
  ["phone", { width: 390, height: 844 }, { isMobile: true, hasTouch: true }],
]
for (const [name, viewport, options] of layouts) {
  const { browser, page, problems } = await openPage(viewport, options)
  const added = await page.evaluate(
    async ({ long, writeHeaders }) => {
      const answer = await fetch("api/networks", {
        method: "POST",
        headers: writeHeaders,
        body: JSON.stringify({ preset: "custom", values: { nick: "wide" }, address: "127.0.0.1:1", tls: false, channels: [long] }),
      })
      return answer.ok ? (await answer.json()).id : null
    },
    { long, writeHeaders },
  )
  if (name === "phone") {
    await page.getByRole("button", { name: "Show networks and channels" }).tap()
    await page.locator(".panes[data-shown='start']").waitFor()
  }
  const room = page.locator(".room", { hasText: long })
  await room.scrollIntoViewIfNeeded()
  await room.waitFor()
  const measured = await room.evaluate((row) => {
    const scroll = row.closest(".sidebar-scroll")
    const label = row.querySelector(".room-name")
    return {
      scroll: scroll.scrollWidth - scroll.clientWidth,
      within: row.getBoundingClientRect().left >= 0 && Math.round(row.getBoundingClientRect().right) <= Math.min(innerWidth, Math.round(scroll.getBoundingClientRect().right)),
      cut: label.scrollWidth > label.clientWidth && getComputedStyle(label).textOverflow === "ellipsis",
    }
  })
  check(added !== null && measured.scroll === 0, `${name}: a long channel name never makes the sidebar scroll sideways`, JSON.stringify(measured))
  check(measured.within && measured.cut, `${name}: the long name stops at the sidebar's edge with an ellipsis`, JSON.stringify(measured))
  if (added !== null) {
    await page.evaluate(async ({ id, writeHeaders }) => fetch(`api/networks/${id}`, { method: "DELETE", headers: writeHeaders }), { id: added, writeHeaders })
  }
  const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR"))
  check(real.length === 0, `${name}: the console stays clean`, real.join(" | "))
  await browser.close()
}

if (failures.length > 0) {
  console.log(`${failures.length} sidebar checks failed`)
  process.exit(1)
}
console.log("sidebar check passed")
