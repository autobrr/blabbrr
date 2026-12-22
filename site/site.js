const root = document.documentElement
const toggle = document.querySelector(".theme-toggle")
const darkMode = matchMedia("(prefers-color-scheme: dark)")
const reducedMotion = matchMedia("(prefers-reduced-motion: reduce), (-webkit-transform-3d: 0)")
const darkThemeColor = document.querySelector('meta[name="theme-color"][media]')
const gallery = document.querySelector("#screenshots")
const screens = gallery?.querySelector(".screens")
const desktop = screens?.querySelector(".desktop")
const phone = screens?.querySelector(".phone")
const scenes = gallery ? [...gallery.querySelectorAll(".scenes a")] : []
const viewer = document.querySelector("dialog")
const [previous, next, closeViewer] = viewer ? viewer.querySelectorAll("button") : []
let current = scenes[0]
let enlarged = desktop
let theme = root.dataset.theme || systemTheme()
let transition

function systemTheme() {
  return darkMode.matches ? "dark" : "light"
}

function showTheme() {
  root.dataset.theme = theme
  if (darkThemeColor) darkThemeColor.media = theme === "dark" ? "all" : "not all"
  const action = theme === "dark" ? "Switch to light mode" : "Switch to dark mode"
  if (toggle) {
    toggle.setAttribute("aria-label", action)
    toggle.title = action
  }
  if (gallery) {
    setScreenshotTheme(theme)
    for (const scene of scenes) scene.href = screenshot(scene, desktop)
    updateGallery()
  }
}

function saveTheme() {
  try {
    if (theme === systemTheme()) localStorage.removeItem("blabbrr.site.theme")
    else localStorage.setItem("blabbrr.site.theme", theme)
  } catch {}
}

showTheme()
darkMode.addEventListener("change", () => {
  theme = systemTheme()
  transition?.skipTransition()
  showTheme()
  saveTheme()
})
if (toggle) {
  toggle.disabled = false
  toggle.addEventListener("click", () => {
    theme = theme === "dark" ? "light" : "dark"
    saveTheme()
    if (!document.startViewTransition || reducedMotion.matches || transition) {
      transition?.skipTransition()
      showTheme()
      return
    }
    const { x, y, width, height } = toggle.getBoundingClientRect()
    root.style.setProperty("--origin", `${x + width / 2}px ${y + height / 2}px`)
    transition = document.startViewTransition(showTheme)
    transition.ready.catch(() => {})
    transition.finished.then(() => { transition = undefined })
  })
}

const sky = document.querySelector(".sky")
let inView = false
let rest

function moveSky() {
  if (!sky) return
  clearTimeout(rest)
  const active = inView && !document.hidden && !viewer?.open && !reducedMotion.matches
  sky.classList.toggle("moving", active)
  if (!active) return
  rest = setTimeout(() => {
    sky.classList.remove("moving")
    document.addEventListener("pointermove", moveSky, { once: true })
  }, 20000)
}

if (sky) {
  new IntersectionObserver(([entry]) => {
    inView = entry.isIntersecting
    moveSky()
  }).observe(sky)
  document.addEventListener("visibilitychange", moveSky)
  document.addEventListener("pointerdown", moveSky)
  document.addEventListener("keydown", moveSky)
  reducedMotion.addEventListener("change", moveSky)
}

function screenshot(scene, preview, mode = theme) {
  const device = preview === phone ? "-phone" : ""
  const variant = mode === "light" ? "-light" : ""
  return `screenshots/showcase/${scene.dataset.scene}${device}${variant}.png`
}

const visibleScreenshots = new Set()
const preparedPairs = new Set()
let toggleVisible = false

function preloadScreenshots() {
  const connection = navigator.connection
  if (!toggleVisible || document.hidden || viewer.open || connection?.saveData) return
  if (connection?.effectiveType === "2g" || connection?.effectiveType === "slow-2g") return
  if ([...visibleScreenshots].some((image) => !image.complete)) return
  for (const image of visibleScreenshots) {
    const dark = image.src
    if (!image.naturalWidth || preparedPairs.has(dark)) continue
    preparedPairs.add(dark)
    const alternate = new Image()
    alternate.fetchPriority = "low"
    alternate.src = theme === "light" ? dark : image.previousElementSibling.srcset
    alternate.decode().catch(() => preparedPairs.delete(dark))
  }
}

const screenshotObserver = new IntersectionObserver((entries) => {
  for (const { target, isIntersecting } of entries) {
    if (target === toggle) toggleVisible = isIntersecting
    else if (isIntersecting) visibleScreenshots.add(target)
    else visibleScreenshots.delete(target)
  }
  preloadScreenshots()
})
if (gallery && viewer) {
  window.addEventListener("load", () => {
    if (toggle) screenshotObserver.observe(toggle)
    for (const image of gallery.querySelectorAll("picture img")) screenshotObserver.observe(image)
  })
  gallery.addEventListener("load", preloadScreenshots, true)
  document.addEventListener("visibilitychange", preloadScreenshots)
  viewer.addEventListener("close", preloadScreenshots)
}

function plainClick(event) {
  return !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey
}

function updateGallery() {
  desktop.href = current.href
  phone.href = screenshot(current, phone)
  if (!viewer.open) return
  const image = viewer.querySelector("img")
  image.src = enlarged.href
  image.alt = enlarged.querySelector("img").alt
  viewer.querySelector("span").textContent = current.textContent.trim()
}

function selectScene(scene) {
  if (current === scene) return
  current.removeAttribute("aria-current")
  current = scene
  current.setAttribute("aria-current", "true")
  for (const preview of [desktop, phone]) {
    const image = preview.querySelector("img")
    preview.querySelector("source").srcset = screenshot(scene, preview, "light")
    image.src = screenshot(scene, preview, "dark")
    image.alt = scene.dataset.alt + (preview === phone ? " on iPhone" : " on desktop")
  }
  updateGallery()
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

if (gallery && viewer) {
  for (const preview of [desktop, phone]) {
    preview.addEventListener("click", (event) => {
      if (!plainClick(event) || !viewer.showModal) return
      event.preventDefault()
      enlarged = preview
      viewer.showModal()
      moveSky()
      updateGallery()
    })
  }

  function step(direction) {
    selectScene(scenes[(scenes.indexOf(current) + direction + scenes.length) % scenes.length])
  }

  previous.addEventListener("click", () => step(-1))
  next.addEventListener("click", () => step(1))
  closeViewer.addEventListener("click", () => viewer.close())
  viewer.addEventListener("close", moveSky)
  viewer.addEventListener("click", (event) => {
    if (event.target === viewer) viewer.close()
  })
  viewer.addEventListener("keydown", (event) => {
    if (event.key === "ArrowLeft") step(-1)
    if (event.key === "ArrowRight") step(1)
  })
}

const copyTemplate = document.querySelector("#copy")
if (copyTemplate) for (const terminal of document.querySelectorAll(".terminal")) {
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
