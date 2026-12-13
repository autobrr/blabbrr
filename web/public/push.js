function whole(value) {
  return Number.isInteger(value) && value > 0
}

async function show(event) {
  let note = null
  try {
    note = event.data === null ? null : event.data.json()
  } catch {
    note = null
  }
  const buffer = whole(note?.buffer) ? note.buffer : null
  const message = whole(note?.message) ? note.message : null
  await self.registration.showNotification(typeof note?.title === "string" ? note.title : "blabbrr", {
    body: typeof note?.body === "string" ? note.body : "Someone mentioned you.",
    tag: buffer === null ? "blabbrr" : `buffer-${buffer}`,
    renotify: true,
    icon: new URL("icon-192.png", self.registration.scope).href,
    data: { buffer, message },
  })
}

async function open(target) {
  const known = target !== null && typeof target === "object" && whole(target.buffer) && whole(target.message)
  const home = new URL(self.registration.scope)
  const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true })
  const client = windows.find(({ url }) => {
    const page = new URL(url)
    return page.origin === home.origin && (page.pathname === home.pathname || page.pathname === home.pathname + "index.html")
  })
  if (client === undefined) {
    if (known) {
      home.search = new URLSearchParams({ buffer: String(target.buffer), message: String(target.message) }).toString()
    }
    await self.clients.openWindow(home.href)
    return
  }
  if (known) {
    client.postMessage({ type: "snug-open", buffer: target.buffer, message: target.message })
  }
  await client.focus().catch(() => undefined)
}

self.addEventListener("push", (event) => {
  event.waitUntil(show(event))
})

self.addEventListener("notificationclick", (event) => {
  event.notification.close()
  event.waitUntil(open(event.notification.data))
})
