import { execFileSync } from "node:child_process"
import { readFile, writeFile } from "node:fs/promises"
import { fileURLToPath } from "node:url"

const asset = (file) => new URL("../public/" + file, import.meta.url)
const mark = await readFile(asset("icon.svg"), "utf8")
const tile = (side, radius, padding = 0) => {
  const image = mark.replace("<svg ", `<svg x="${(512 - side) / 2 + side * 0.02}" y="${(512 - side) / 2}" width="${side}" height="${side}" `)
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">
  <rect x="${padding}" y="${padding}" width="${512 - padding * 2}" height="${512 - padding * 2}" rx="${radius}" fill="#202a3c"/>
  ${image.trim()}
</svg>
`
}
async function png(file, size, input) {
  const result = execFileSync("rsvg-convert", ["-w", String(size), "-h", String(size)], { input })
  await writeFile(asset(file), result)
}

await png("bunny.png", 128, mark)
for (const size of [192, 512]) await png(`icon-${size}.png`, size, tile(412, 112))
const maskable = tile(336, 0)
await writeFile(asset("icon-maskable.svg"), maskable)
await png("icon-maskable-512.png", 512, maskable)
await png("apple-touch-icon.png", 180, tile(412, 0))
await png("icon-mac.png", 1024, tile(340, 93, 50))
execFileSync("magick", [fileURLToPath(asset("icon-512.png")), "-strip",
  "-define", "icon:auto-resize=256,128,64,48,40,32,24,20,16", "-define", "icon:png-compression-size=256",
  fileURLToPath(new URL("../../native/windows/blabbrr.ico", import.meta.url))])
