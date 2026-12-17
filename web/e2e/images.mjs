import { readFileSync } from "node:fs"
import assert from "node:assert/strict"

import { openPage, openSettings, savePreference } from "./browser.mjs"

const { browser, page, context } = await openPage({ width: 390, height: 800 }, { hasTouch: true })
try {
  const transfers = []
  let heicLoads = 0
  context.on("request", request => {
    if (/\/heic-[^/]+\.wasm$/.test(request.url())) heicLoads++
  })
  const button = name => page.getByRole("button", { name, exact: true })
  const field = page.locator(".composer textarea")
  const picker = page.locator(".composer input[type=file]").first()
  page.on("request", request => {
    if (new URL(request.url()).pathname === "/api/uploads") transfers.push(request)
  })
  await field.fill("trail map")
  const photo = await page.evaluate(() => {
    const canvas = document.createElement("canvas")
    canvas.width = 3072
    canvas.height = 768
    const ctx = canvas.getContext("2d")
    ctx.fillStyle = "red"
    ctx.fillRect(0, 0, 1536, 768)
    return canvas.toDataURL().split(",")[1]
  })
  const png = Buffer.from(photo, "base64")
  const paste = async (input = photo) => field.evaluate((node, { source, padding }) => {
    const data = new DataTransfer()
    data.items.add(new File([Uint8Array.fromBase64(source), "SYNTH_GPS", new Uint8Array(padding)], "location.png", { type: "image/png" }))
    node.dispatchEvent(new ClipboardEvent("paste", { bubbles: true, cancelable: true, clipboardData: data }))
  }, { source: input, padding: input === photo ? 1 << 20 : 0 })
  const check = async (format, width) => {
    await page.waitForFunction(ext => document.querySelector(".composer textarea").value.endsWith("." + ext + " "), format)
    const link = (await field.inputValue()).trim().split(" ").at(-1)
    assert.match(link, /\/uploads\/[a-z2-7]{16}\/[a-f0-9-]{36}\.(webp|png|jpeg)$/)
    const response = await context.request.get(link)
    assert.equal(response.headers()["content-type"], "image/" + format)
    const bytes = await response.body()
    assert(!bytes.includes("SYNTH_GPS"))
    if (format === "webp") {
      assert.equal(bytes.readUInt32LE(4) + 8, bytes.length)
      const chunks = []
      for (let at = 12; at < bytes.length;) {
        const size = bytes.readUInt32LE(at + 4)
        chunks.push(bytes.toString("ascii", at, at + 4))
        at += 8 + size + (size & 1)
      }
      assert.deepEqual(chunks, ["VP8X", "ALPH", "VP8 "])
      assert.equal(bytes[20], 0x10, "only the alpha flag is set")
    } else if (format === "png") {
      for (let at = 8; at < bytes.length; at += 12 + bytes.readUInt32BE(at)) {
        assert(["IHDR", "PLTE", "tRNS", "IDAT", "IEND"].includes(bytes.toString("ascii", at + 4, at + 8)))
      }
    }
    const pixels = await page.evaluate(async url => {
      const image = await createImageBitmap(await (await fetch(url)).blob())
      const canvas = new OffscreenCanvas(image.width, image.height)
      const ctx = canvas.getContext("2d")
      ctx.drawImage(image, 0, 0)
      return [image.width, image.height, ctx.getImageData(10, 10, 1, 1).data[0] > 240, ctx.getImageData(image.width - 10, 10, 1, 1).data[3]]
    }, link)
    assert.deepEqual(pixels, [width, width / 4, true, format === "jpeg" ? 255 : 0])
    assert.equal(transfers.at(-1).headers()["content-type"], "image/" + format)
    return link
  }
  await paste()
  await button("Allow uploads").tap()
  const first = await check("webp", 2048)
  await picker.setInputFiles({ name: "map.png", mimeType: "image/png", buffer: png })
  await button("Original resolution").tap()
  await check("png", 3072)
  await picker.setInputFiles([
    { name: "broken.jpg", mimeType: "image/jpeg", buffer: Buffer.from([255, 216, 255, 225]) },
    { name: "animation.gif", mimeType: "image/gif", buffer: Buffer.from("GIF89a") },
  ])
  for (const name of ["broken.jpg", "animation.gif"]) {
    await page.getByRole("alertdialog").getByText(name).waitFor()
    assert.equal(await button("Optimized").count(), 0)
    await button("Cancel").tap()
  }
  assert.equal(transfers.length, 2)
  assert.equal(heicLoads, 0)
  const fixture = name => readFileSync(new URL("../src/core/media/" + name + ".test.heic", import.meta.url))
  const heic = name => ({ name: name + ".heic", mimeType: "image/heic", buffer: fixture(name) })
  await field.fill("album")
  await picker.setInputFiles([heic("pq"), heic("mirror"), heic("bt709"), heic("gainmap")])
  await page.getByRole("alertdialog").getByText("pq.heic").waitFor()
  assert.equal(await button("Optimized").count(), 0)
  await button("Cancel").tap()
  await button("Original resolution").tap()
  await button("Original resolution").tap()
  await button("Optimized").tap()
  await page.waitForFunction(() => document.querySelector(".composer textarea").value.endsWith(".webp "))
  const [draft, mirror, bt709, gainmap] = (await field.inputValue()).trim().split(" ")
  assert.equal(draft, "album")
  assert.match(mirror, /\/[a-f0-9-]{36}\.png$/)
  assert.match(bt709, /\/[a-f0-9-]{36}\.png$/)
  assert.match(gainmap, /\/[a-f0-9-]{36}\.webp$/)
  assert.equal(transfers.length, 5)
  assert(heicLoads > 0)
  for (const [url, x, y, width, height, red, green] of [
    [mirror, 10, 10, 384, 512, 230, 34],
    [bt709, 112, 32, 256, 64, 79, 79],
    [gainmap, 400, 100, 1024, 768, 241, 9],
  ]) {
    const [w, h, r, g] = await page.evaluate(async ([url, x, y]) => {
      const image = await createImageBitmap(await (await fetch(url)).blob())
      const ctx = new OffscreenCanvas(image.width, image.height).getContext("2d")
      ctx.drawImage(image, 0, 0)
      return [image.width, image.height, ...ctx.getImageData(x, y, 1, 1).data]
    }, [url, x, y])
    assert.deepEqual([w, h], [width, height])
    assert(Math.abs(r - red) < 7 && Math.abs(g - green) < 7, [r, g].join(","))
  }
  await picker.setInputFiles(heic("mirror"))
  await button("Original file").tap()
  await page.getByText("Upload original file?").waitFor()
  assert.equal(transfers.length, 5)
  await button("Original file").tap()
  await page.waitForFunction(() => document.querySelector(".composer textarea").value.endsWith("/mirror.heic "))
  assert.deepEqual(await (await context.request.get((await field.inputValue()).trim().split(" ").at(-1))).body(), fixture("mirror"))
  let opaque
  const other = await openPage()
  try {
    const panel = await openSettings(other.page, "uploads")
    const choose = (key, value, name) => savePreference(other.page, key, value, () => panel.getByRole("radio", { name, exact: true }).click())
    await choose("imageFormat", "png", "PNG")
    assert.equal(await panel.getByRole("heading", { name: "Quality" }).count(), 0)
    await choose("imageEdge", 1024, "1024 px")
    await choose("imageMode", "resolution", "Original resolution")
    await page.reload()
    await field.fill("restarted")
    await paste()
    await check("png", 3072)
    await choose("imageMode", "optimized", "Optimized")
    await page.reload()
    await field.fill("smaller")
    await paste()
    await check("png", 1024)
    await choose("imageFormat", "jpeg", "JPEG")
    opaque = await page.evaluate(() => {
      const canvas = document.createElement("canvas")
      canvas.width = 4608
      canvas.height = 1152
      const ctx = canvas.getContext("2d")
      ctx.fillStyle = "red"
      ctx.fillRect(0, 0, 4608, 1152)
      for (let i = 128; i < 4480; i += 31) {
        ctx.fillStyle = "rgb(" + i % 255 + ", 100, 10)"
        ctx.fillRect(i, 0, 19, 1152)
      }
      return canvas.toDataURL().split(",")[1]
    })
    await choose("imageEdge", 4096, "4096 px")
    const sizes = []
    for (const quality of [70, 95]) {
      await choose("imageQuality", quality, String(quality))
      await page.reload()
      await field.fill("quality " + quality)
      await paste(opaque)
      const url = await check("jpeg", 4096)
      const bytes = await (await context.request.get(url)).body()
      assert.equal(bytes.readUInt16BE(), 0xffd8)
      assert(!bytes.includes("Exif") && !bytes.includes("xmpmeta"))
      for (let at = 2; bytes[at + 1] !== 0xda; at += 2 + bytes.readUInt16BE(at + 2)) {
        assert.equal(bytes[at], 0xff)
        const marker = bytes[at + 1]
        assert.notEqual(marker, 0xfe)
        if (marker >= 0xe0 && marker <= 0xef) {
          assert.equal(marker, 0xe0)
          assert.equal(bytes.toString("ascii", at + 4, at + 9), "JFIF\0")
        }
      }
      sizes.push(bytes.length)
    }
    assert(sizes[1] > sizes[0])
    await paste()
    await button("Use PNG").tap()
    await check("png", 3072)
    assert.equal(transfers.length, 11)
  } finally {
    await other.browser.close()
  }
  await context.route("**/image.worker-*.js", async route => {
    const response = await route.fetch()
    const substitute = "OffscreenCanvasRenderingContext2D.prototype.isContextLost = undefined; const encode = OffscreenCanvas.prototype.convertToBlob; OffscreenCanvas.prototype.convertToBlob = function () { return encode.call(this, { type: 'image/png' }) };"
    await route.fulfill({ response, body: substitute + await response.text() })
  })
  await paste(opaque)
  await button("Use PNG").waitFor()
  await button("Original file").tap()
  await page.getByText("Upload original file?").waitFor()
  await button("Cancel").tap()
  assert.equal(transfers.length, 11)
  await paste(opaque)
  await button("Use PNG").tap()
  await page.waitForFunction(() => document.querySelector(".composer textarea").value.match(/\.png /g)?.length === 2)
  assert.equal(transfers.length, 12)
  const settings = await openSettings(page, "uploads")
  await savePreference(page, "imageFormat", "webp", () => settings.getByRole("radio", { name: "WebP" }).tap())
  await savePreference(page, "imageEdge", 2048, () => settings.getByRole("radio", { name: "2048 px" }).tap())
  await page.reload()
  const wasm = page.waitForResponse(response => response.url().endsWith(".wasm") && response.ok())
  await field.fill("still writing")
  await paste()
  await wasm
  assert.notEqual(await check("webp", 2048), first)
  assert((await field.inputValue()).startsWith("still writing "))
  assert.equal(transfers.length, 13)
  const large = heic("large-mdat")
  const size = large.buffer.indexOf("mdat") + 4
  const overrun = Buffer.from(large.buffer)
  overrun.writeBigUInt64BE(overrun.readBigUInt64BE(size) + 1n, size)
  await field.fill("extended")
  await picker.setInputFiles([
    { ...large, name: "short.heic", buffer: large.buffer.subarray(0, size + 7) },
    { ...large, name: "overrun.heic", buffer: overrun },
    large, heic("wide-iloc"),
  ])
  for (const name of ["short.heic", "overrun.heic"]) {
    await page.getByRole("alertdialog").getByText(name).waitFor()
    assert.equal(await button("Optimized").count(), 0)
    await button("Cancel").tap()
  }
  assert.equal(transfers.length, 13)
  await page.getByRole("alertdialog").getByText(large.name).waitFor()
  assert.equal(await button("Original resolution").count(), 1)
  await button("Original resolution").tap()
  await button("Optimized").tap()
  await page.waitForFunction(() => document.querySelector(".composer textarea").value.endsWith(".webp "))
  const [text, full, scaled] = (await field.inputValue()).trim().split(" ")
  assert.equal(text, "extended")
  assert.match(full, /\.png$/)
  assert.match(scaled, /\.webp$/)
  assert.equal(transfers.length, 15)
  console.log("images check passed")
} finally {
  await browser.close()
}
