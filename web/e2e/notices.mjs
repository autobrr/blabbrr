export async function measureNotice(toast) {
  return toast.evaluate(async (node) => {
    await document.fonts.ready
    await new Promise(requestAnimationFrame)
    await Promise.all(node.parentElement.getAnimations({ subtree: true }).map((animation) => animation.finished))
    const title = node.querySelector("[data-title]")
    const action = node.querySelector("[data-button]")
    const rect = (element) => {
      const { x, y, width, height } = element.getBoundingClientRect()
      return [x, y, width, height]
    }
    const lab = (color) => {
      const probe = document.body.appendChild(document.createElement("span"))
      probe.style.color = "oklab(from " + color + " l a b / alpha)"
      const [l, a, b, alpha = 1] = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
      probe.remove()
      return [l, a, b, alpha]
    }
    const style = getComputedStyle(title)
    return {
      width: innerWidth, box: rect(node), title: rect(title), message: title.textContent,
      fill: lab(getComputedStyle(node).backgroundColor), ink: lab(style.color),
      size: parseFloat(style.fontSize), weight: Number(style.fontWeight),
      action: action && { label: action.textContent, box: rect(action) },
    }
  })
}
