const gallery = document.querySelector("#screenshots")
const screens = gallery.querySelector(".screens")
const desktop = screens.querySelector(".desktop")
const phone = screens.querySelector(".phone")
const scenes = [...gallery.querySelectorAll(".scenes a")]
const viewer = document.querySelector("dialog")
const [previous, next, closeViewer] = viewer.querySelectorAll("button")
let current = scenes[0]
let enlarged = desktop

function plainClick(event) {
  return !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey
}

function updateViewer() {
  if (!viewer.open) return
  const image = viewer.querySelector("img")
  image.src = enlarged.href
  image.alt = enlarged.querySelector("img").alt
  viewer.querySelector("span").textContent = current.textContent.trim()
}

function selectScene(scene) {
  current.removeAttribute("aria-current")
  current = scene
  current.setAttribute("aria-current", "true")
  for (const preview of [desktop, phone]) {
    const image = preview.querySelector("img")
    preview.href = preview === phone ? scene.dataset.phone : scene.href
    image.src = preview.href
    image.alt = scene.dataset.alt + (preview === phone ? " on iPhone" : " on desktop")
  }
  updateViewer()
}

for (const scene of scenes) {
  scene.addEventListener("click", (event) => {
    if (!plainClick(event)) return
    event.preventDefault()
    selectScene(scene)
    const { bottom, height } = screens.getBoundingClientRect()
    if (bottom < Math.min(height, window.innerHeight) / 2) {
      gallery.scrollIntoView({ block: "end" })
    }
  })
}

for (const preview of [desktop, phone]) {
  preview.addEventListener("click", (event) => {
    if (!plainClick(event) || !viewer.showModal) return
    event.preventDefault()
    enlarged = preview
    viewer.showModal()
    updateViewer()
  })
}

function step(direction) {
  selectScene(scenes[(scenes.indexOf(current) + direction + scenes.length) % scenes.length])
}

previous.addEventListener("click", () => step(-1))
next.addEventListener("click", () => step(1))
closeViewer.addEventListener("click", () => viewer.close())
viewer.addEventListener("click", (event) => {
  if (event.target === viewer) viewer.close()
})
viewer.addEventListener("keydown", (event) => {
  if (event.key === "ArrowLeft") step(-1)
  if (event.key === "ArrowRight") step(1)
})

const copyTemplate = document.querySelector("#copy")
for (const terminal of document.querySelectorAll(".terminal")) {
  const heading = terminal.querySelector("div")
  const commands = terminal.querySelector("code")
  const copy = copyTemplate.content.firstElementChild.cloneNode(true)
  const label = copy.querySelector("span")
  copy.setAttribute("aria-label", "Copy " + heading.textContent)
  heading.append(copy)
  let reset
  copy.addEventListener("click", async () => {
    if (copy.ariaBusy === "true") return
    copy.focus({ preventScroll: true })
    clearTimeout(reset)
    delete copy.dataset.copied
    copy.ariaBusy = "true"
    label.textContent = "Copying…"
    let deadline
    try {
      await Promise.race([
        navigator.clipboard.writeText(commands.textContent),
        new Promise((_, reject) => { deadline = setTimeout(reject, 4000) }),
      ])
      copy.dataset.copied = ""
      label.textContent = "Copied!"
    } catch {
      if (document.activeElement === copy) window.getSelection().selectAllChildren(commands)
      label.textContent = "Copy manually"
    } finally {
      clearTimeout(deadline)
      copy.ariaBusy = "false"
    }
    reset = setTimeout(() => {
      delete copy.dataset.copied
      label.textContent = "Copy"
    }, 2400)
  })
}
