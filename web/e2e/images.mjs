import assert from "node:assert/strict"

import { openPage } from "./browser.mjs"

const { browser, page, context } = await openPage({ width: 390, height: 800 }, { hasTouch: true })
try {
  const transfers = []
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
  const paste = async () => field.evaluate((node, source) => {
    const data = new DataTransfer()
    data.items.add(new File([Uint8Array.fromBase64(source), "SYNTH_GPS", new Uint8Array(1 << 20)], "location.png", { type: "image/png" }))
    node.dispatchEvent(new ClipboardEvent("paste", { bubbles: true, cancelable: true, clipboardData: data }))
  }, photo)
  const check = async (format, width) => {
    await page.waitForFunction(ext => document.querySelector(".composer textarea").value.endsWith("." + ext + " "), format)
    const link = (await field.inputValue()).trim().split(" ").at(-1)
    assert.match(link, /\/uploads\/[a-z2-7]{16}\/[a-f0-9-]{36}\.(webp|png)$/)
    const response = await context.request.get(link)
    assert.equal(response.headers()["content-type"], "image/" + format)
    const bytes = await response.body()
    assert(!bytes.includes("SYNTH_GPS"))
    if (format === "webp") assert(bytes.includes("VP8 "))
    const pixels = await page.evaluate(async url => {
      const image = await createImageBitmap(await (await fetch(url)).blob())
      const canvas = new OffscreenCanvas(image.width, image.height)
      const ctx = canvas.getContext("2d")
      ctx.drawImage(image, 0, 0)
      return [image.width, image.height, ctx.getImageData(10, 10, 1, 1).data[0] > 240, ctx.getImageData(image.width - 10, 10, 1, 1).data[3]]
    }, link)
    assert.deepEqual(pixels, [width, width / 4, true, 0])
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
  await context.route("**/image.worker-*.js", async route => {
    const response = await route.fetch()
    const substitute = "OffscreenCanvasRenderingContext2D.prototype.isContextLost = undefined; const encode = OffscreenCanvas.prototype.convertToBlob; OffscreenCanvas.prototype.convertToBlob = function () { return encode.call(this, { type: 'image/png' }) };"
    await route.fulfill({ response, body: substitute + await response.text() })
  })
  const wasm = page.waitForResponse(response => response.url().endsWith(".wasm") && response.ok())
  await field.fill("still writing")
  await paste()
  await wasm
  assert.notEqual(await check("webp", 2048), first)
  assert((await field.inputValue()).startsWith("still writing "))
  assert.equal(transfers.length, 3)
  console.log("images check passed")
} finally {
  await browser.close()
}
