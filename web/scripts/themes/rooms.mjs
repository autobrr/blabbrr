import { Features, transformStyleAttribute } from "lightningcss"

function rgb(value) {
  const { code } = transformStyleAttribute({ code: Buffer.from("color:" + value), include: Features.Colors })
  let rgb
  transformStyleAttribute({ code, visitor: { Color(color) {
    if (color.type === "rgb") rgb ??= [color.r, color.g, color.b]
  } } })
  if (!rgb) throw new Error("No sRGB fallback for " + value)
  return rgb
}

function luminance(color) {
  const [r, g, b] = color.map(channel => channel / 255).map(c => c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function mix(from, to, fraction) {
  return from.map((c, i) => Math.round(c + (to[i] - c) * fraction))
}

export function roomColors(sidebar, foreground) {
  const surface = rgb(sidebar)
  const ink = rgb(foreground)
  const group = luminance(mix(surface, ink, 0.05))
  const strongest = group < 0.17913 ? [255, 255, 255] : [0, 0, 0]
  const readable = (base, target) => {
    for (let step = 0; step <= 40; step++) {
      const color = mix(base, strongest, step / 40)
      const l = luminance(color)
      if (step === 40 || (Math.max(l, group) + 0.05) / (Math.min(l, group) + 0.05) >= target) {
        return "#" + color.map(c => c.toString(16).padStart(2, "0")).join("")
      }
    }
  }
  const vivid = Math.max(...ink) - Math.min(...ink) > 80
  return {
    "--room-read": readable(mix(surface, ink, 0.73), 5.2),
    "--room-unread": readable(mix(ink, strongest, vivid ? 0.08 : 0.61), 11),
    "--room-detail": readable(mix(surface, ink, 0.69), 4.8),
  }
}
