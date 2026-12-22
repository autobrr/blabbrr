import assert from "node:assert/strict"
import test from "node:test"

import { openPage } from "../web/e2e/browser.mjs"

const url = new URL("index.html", import.meta.url).href

async function checkSky(page, theme) {
  const image = await page.screenshot({ clip: { x: 1, y: 1, width: 1, height: 1 } })
  const [red, green, blue] = await page.evaluate(async (png) => {
    const bitmap = await createImageBitmap(new Blob([new Uint8Array(png)], { type: "image/png" }))
    const paint = new OffscreenCanvas(1, 1).getContext("2d")
    paint.drawImage(bitmap, 0, 0)
    return [...paint.getImageData(0, 0, 1, 1).data]
  }, [...image])
  const day = red < 160 && green > 150 && blue > 210
  const night = red < 25 && green < 25 && blue < 60
  assert.ok(theme === "light" ? day : night, `${theme} sky painted rgb(${red}, ${green}, ${blue})`)
}

test("the lookout and clouds keep their proportions as the valley widens", async (t) => {
  const valley = (size) => new URL(`assets/valley-${size}.svg`, url).href
  const { browser, page } = await openPage(
    { width: 320, height: 715 }, { offline: true },
    { url: valley("mobile"), signedIn: false, ready: ".lookout" },
  )
  t.after(() => browser.close())
  for (const [width, height] of [[320, 715], [760, 715], [761, 750], [1440, 880], [3440, 1000], [5120, 1000]]) {
    if (width === 761) await page.goto(valley("desktop"))
    await page.setViewportSize({ width, height })
    const scales = await page.locator(".lookout, .clouds svg").evaluateAll((objects) => objects.map((object) => {
      const { a, d } = object.getScreenCTM()
      return { x: a, y: d }
    }))
    assert.ok(scales.length > 1)
    for (const { x, y } of scales) assert.equal(x, y, `scale at ${width}px`)
  }
})

test("the selected screenshot follows the theme without speculative downloads on Save-Data", async (t) => {
  const downloads = new Set()
  const { browser, page, problems } = await openPage(
    { width: 1440, height: 900 }, { offline: true, colorScheme: "light", reducedMotion: "reduce" },
    {
      url, signedIn: false, ready: ".theme-toggle:enabled",
      async prepare(context) {
        await context.addInitScript(() => {
          Object.defineProperty(navigator, "connection", { value: { saveData: true } })
        })
        context.on("request", (request) => {
          if (request.url().endsWith(".png")) downloads.add(request.url().split("/").pop())
        })
      },
    },
  )
  t.after(() => browser.close())
  const gallery = page.locator("#screenshots")
  const desktop = gallery.locator(".desktop")
  const phone = gallery.locator(".phone")
  const dialog = page.locator("dialog")
  const path = (file) => new URL(`screenshots/showcase/${file}.png`, url).href
  async function check(screen, file, full = file) {
    const src = await screen.locator("img").evaluate(async (img) => {
      await img.decode()
      return img.currentSrc
    })
    assert.equal(src, path(file))
    if (screen !== dialog) assert.equal(await screen.evaluate((a) => a.href), path(full))
  }
  await check(desktop, "chat-light")
  await check(phone, "chat-phone-light")
  const search = gallery.getByRole("link", { name: "Search", exact: true })
  await check(search, "search-thumb-light", "search-light")
  assert.ok([...downloads].every((file) => file.endsWith("-light.png")))
  assert.ok(!downloads.has("search-light.png"))
  await search.click()
  await check(desktop, "search-light")
  await check(phone, "search-phone-light")
  await phone.click()
  await check(dialog, "search-phone-light")
  await page.emulateMedia({ colorScheme: "dark" })
  await page.waitForSelector('html[data-theme="dark"]')
  await check(dialog, "search-phone")
  await page.keyboard.press("ArrowRight")
  await check(dialog, "jump-phone")
  await page.keyboard.press("Escape")
  await check(desktop, "jump")
  await page.locator(".theme-toggle").click()
  await check(desktop, "jump-light")
  await check(gallery.locator(".scenes [aria-current]"), "jump-thumb-light", "jump-light")
  assert.deepEqual(problems, [])
})

for (const [width, scheme, shots] of [
  [390, "dark", ["chat-phone"]],
  [800, "light", ["chat"]],
  [1440, "dark", ["chat", "chat-phone"]],
]) {
  test(`the first theme switch uses preloaded screenshots at ${width}px`, async (t) => {
    const downloads = []
    const { browser, page, problems } = await openPage(
      { width, height: 800 }, { offline: true, colorScheme: "dark", reducedMotion: "reduce" },
      {
        url, signedIn: false, ready: ".theme-toggle:enabled",
        async prepare(context) {
          if (scheme === "light") {
            await context.addInitScript(() => localStorage.setItem("blabbrr.site.theme", "light"))
          }
          context.on("requestfinished", (request) => {
            if (request.url().endsWith(".png")) downloads.push(request.url().split("/").pop())
          })
        },
      },
    )
    t.after(() => browser.close())
    const files = (mode) => shots.map((shot) => shot + (mode === "light" ? "-light.png" : ".png"))
    const other = scheme === "dark" ? "light" : "dark"
    const alternate = files(other).sort()
    await t.waitFor(() => assert.ok(alternate.every((name) => downloads.includes(name))), { timeout: 5000 })
    const opposite = downloads.filter((file) => file.endsWith("-light.png") === (other === "light"))
    const first = downloads.indexOf(opposite[0])
    assert.deepEqual(opposite.sort(), alternate)
    for (const file of files(scheme)) assert.ok(downloads.slice(0, first).includes(file))
    await page.locator(".theme-toggle").click()
    const shown = await page.locator(".preview:visible img").evaluateAll((images) =>
      images.map((image) => image.currentSrc.split("/").pop())
    )
    assert.deepEqual(shown.sort(), alternate)
    assert.deepEqual(problems, [])
  })
}

for (const [width, height, system] of [[390, 844, "light"], [1440, 900, "dark"]]) {
  test(`landing page theme and motion at ${width}px`, async (t) => {
    const mobile = width === 390
    const other = system === "dark" ? "light" : "dark"
    const assets = []
    const { browser, page, problems } = await openPage(
      { width, height },
      { colorScheme: system, offline: true, hasTouch: mobile },
      {
        url, signedIn: false, ready: ".theme-toggle:enabled",
        async prepare(context) {
          context.on("request", (request) => {
            const file = new URL(request.url()).pathname.split("/").pop()
            if (file.startsWith("valley-")) assets.push(file)
          })
          await context.clock.install()
        },
      },
    )
    t.after(() => browser.close())
    const button = (mode) => page.getByRole("button", { name: `Switch to ${mode} mode` })
    const motion = (state) => page.waitForFunction((state) => {
      const animations = document.querySelector(".sky").getAnimations({ subtree: true })
      return animations.length > 0 && animations.every((animation) => !animation.pending && animation.playState === state)
    }, state)

    await button(other).waitFor()
    await checkSky(page, system)
    assert.deepEqual(assets, [mobile ? "valley-mobile.svg" : "valley-desktop.svg"])
    await motion("running")
    await page.clock.fastForward(21_000)
    await motion("paused")
    if (mobile) await button(other).tap()
    else await button(other).press("Enter")
    await button(system).waitFor()
    await motion("running")
    await page.reload()
    await button(system).waitFor()
    await page.locator(".preview:visible").first().click()
    await motion("paused")
    await page.keyboard.press("Escape")
    await motion("running")
    await page.evaluate(() => scrollTo({ top: document.body.scrollHeight, behavior: "instant" }))
    await motion("paused")
    await page.evaluate(() => scrollTo({ top: 0, behavior: "instant" }))
    await motion("running")
    await page.emulateMedia({ colorScheme: other, reducedMotion: "reduce" })
    await page.waitForFunction(() => document.getAnimations().length === 0)
    await page.emulateMedia({ colorScheme: system })
    await button(other).waitFor()
    await checkSky(page, system)
    await button(other).press("Space")
    await button(system).waitFor()
    await checkSky(page, other)
    assert.equal(await page.evaluate(() => document.getAnimations().length), 0)
    assert.deepEqual(problems, [])
  })
}

test("the footer opens Privacy and a Support section that needs no GitHub account", async (t) => {
  const { browser, page, problems } = await openPage(
    { width: 1440, height: 900 }, { offline: true, reducedMotion: "reduce" },
    { url, signedIn: false, ready: "#footer" },
  )
  t.after(() => browser.close())
  const footer = page.locator("#footer")
  const support = page.locator("#support")
  assert.equal(await footer.getByRole("link", { name: "Privacy", exact: true }).getAttribute("href"), "/privacy/")
  assert.deepEqual(await support.locator("a").evaluateAll((links) => links.map((a) => a.href)), [
    "mailto:support@blabbrr.app",
    "https://github.com/autobrr/blabbrr/issues",
  ])
  for (const width of [1440, 1050, 760, 601, 600, 390, 320]) {
    await page.setViewportSize({ width, height: 320 })
    await page.evaluate(() => history.replaceState(null, "", location.pathname))
    await footer.getByRole("link", { name: "Support", exact: true }).click()
    await page.waitForFunction(() => {
      const { top, bottom } = document.querySelector("#support-title").getBoundingClientRect()
      return location.hash === "#support" && top >= 0 && bottom <= innerHeight
    })
    assert.ok(await support.getByText("support@blabbrr.app", { exact: false }).first().isVisible())
    const boxes = await page.locator("#footer > *, #support a").evaluateAll((items) => items.map((item) => {
      const { x, right } = item.getBoundingClientRect()
      return { x, right, overflow: item.scrollWidth - item.clientWidth }
    }))
    const heights = await support.locator("a").evaluateAll((cards) => cards.map((card) => card.getBoundingClientRect().height))
    assert.equal(heights[0], heights[1], `the mail address fits on one line at ${width}px`)
    const rows = await page.locator("#footer > a").evaluateAll((links) => links.map((a) => a.getBoundingClientRect().y))
    assert.equal(new Set(rows).size, 1, `the footer links share a row at ${width}px`)
    for (const box of boxes) assert.ok(box.x >= 0 && box.right <= width && box.overflow <= 1, JSON.stringify({ width, box }))
  }
  assert.deepEqual(problems, [])
})

test("history and autobrr setup links fit beside the other features", async (t) => {
  const { browser, page, problems } = await openPage(
    { width: 1280, height: 900 }, { offline: true, reducedMotion: "reduce" },
    { url, signedIn: false, ready: "#features" },
  )
  t.after(() => browser.close())
  const features = page.locator("#features")
  const links = await features.locator("a").evaluateAll((anchors) => anchors.map((a) => a.hash))
  for (const hash of [
    "#move-from-the-lounge",
    "#copy-saved-history-from-soju",
    "#copy-saved-history-from-quassel",
    "#send-live-announcements-to-autobrr",
    "#manage-message-history",
    "#compress-older-messages-in-the-background",
  ]) {
    assert.ok(links.includes(hash), hash)
  }
  for (const width of [1280, 761, 760, 390, 320]) {
    await page.setViewportSize({ width, height: 900 })
    const cards = await features.locator("article").evaluateAll((articles) =>
      articles.map((article) => {
        const { x, right, y, bottom } = article.getBoundingClientRect()
        const title = article.querySelector("h2")
        const lines = Math.round(title.getBoundingClientRect().height / parseFloat(getComputedStyle(title).lineHeight))
        return { x, right, y, bottom, lines, overflow: article.scrollWidth - article.clientWidth }
      })
    )
    assert.equal(cards.length, 6)
    assert.equal(new Set(cards.map(({ x }) => x)).size, width > 760 ? 3 : 1)
    for (const [i, card] of cards.entries()) {
      assert.ok(card.x >= 0 && card.right <= width && card.overflow <= 1 && card.lines === 1, JSON.stringify({ width, card }))
      for (const earlier of cards.slice(0, i)) {
        assert.ok(earlier.bottom <= card.y || earlier.right <= card.x, JSON.stringify({ width, earlier, card }))
      }
    }
  }
  assert.deepEqual(problems, [])
})
