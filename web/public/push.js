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

let pending

function appWindow(client) {
  if (client?.type !== "window") return false
  const home = new URL(self.registration.scope)
  const page = new URL(client.url)
  return page.origin === home.origin && (page.pathname === home.pathname || page.pathname === home.pathname + "index.html")
}

self.addEventListener("message", ({ source, data, ports }) => {
  const ready = data === "snug-listening" || data?.type === "snug-listening"
  const reply = ready ? ports[0] : undefined
  if (!pending || !appWindow(source) || (pending.client !== undefined && source.id !== pending.client)) {
    reply?.postMessage(null)
    return
  }
  if (ready) {
    pending.client = source.id
    if (data.buffer === pending.request.buffer && data.message === pending.request.message) pending.finish()
    else (reply ?? source).postMessage(pending.request)
  } else if (pending.client === source.id && data === pending.request.receipt) pending.finish()
})

function deliver(client, target) {
  const request = { type: "snug-open", buffer: target.buffer, message: target.message, receipt: crypto.randomUUID() }
  pending?.finish()
  return new Promise(resolve => {
    function finish() {
      clearTimeout(expiry)
      pending = undefined
      resolve()
    }
    const expiry = setTimeout(finish, 10000)
    pending = { client: client?.id, request, finish }
    client?.postMessage(request)
  })
}

async function open(target) {
  const known = target !== null && typeof target === "object" && whole(target.buffer) && whole(target.message)
  const home = new URL(self.registration.scope)
  const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true })
  const client = windows.find(appWindow)
  if (!client && known) {
    home.search = new URLSearchParams({ buffer: String(target.buffer), message: String(target.message) }).toString()
  }
  const delivered = known ? deliver(client, target) : undefined
  await Promise.all([delivered, client ? client.focus().catch(() => undefined) : self.clients.openWindow(home.href)])
}

self.addEventListener("push", (event) => {
  event.waitUntil(show(event))
})

self.addEventListener("notificationclick", (event) => {
  event.notification.close()
  event.waitUntil(open(event.notification.data))
})
