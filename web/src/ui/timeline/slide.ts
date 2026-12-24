import { layout } from "@/core/presentation"

const settledMs = 2 * layout.marginSlideMs
const samples = 48

const curve = (() => {
  const damping = 1 - layout.marginSlideBounce
  const natural = (2 * Math.PI) / layout.marginSlideMs
  const damped = natural * Math.sqrt(1 - damping * damping)
  const points = Array.from({ length: samples }, (_, index) => {
    const t = (index / samples) * settledMs
    const away = Math.exp(-damping * natural * t) * (Math.cos(damped * t) + ((damping * natural) / damped) * Math.sin(damped * t))
    return (1 - away).toFixed(4)
  })
  return `linear(${points.join(",")},1)`
})()

export function slideFrom(box: HTMLElement, away: number, taller: number) {
  if (matchMedia("(prefers-reduced-motion: reduce)").matches) return
  box.animate(
    { transform: [`translateY(${away}px)`, "translateY(0px)"], "--taller": [`${taller}px`, "0px"] },
    { duration: settledMs, easing: curve, composite: "add" },
  )
}
