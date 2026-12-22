function whole(value) {
  return Number.isInteger(value) && value > 0
}

const kinds = ["server", "channel", "query"]

async function show(event) {
  let note = null
  try {
    note = event.data === null ? null : event.data.json()
  } catch {
    note = null
  }
  try {
    const response = await fetch(new URL("api/push", self.registration.scope), { cache: "no-store", redirect: "error" })
    if (!response.ok) return
    const { session } = await response.json()
    if (!session || (note !== null && note.session !== session)) return
  } catch {
    return
  }
  if (typeof note?.kind === "string" && !kinds.includes(note.kind)) return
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

async function collect({ source, data, ports: [reply] }) {
  const tap = pending
  if (!tap || !appWindow(source)) {
    reply?.postMessage(null)
    return
  }
  const addressed = data.buffer === tap.request.buffer && data.message === tap.request.message
  if (tap.launch) {
    const launched = await tap.launch
    if (appWindow(launched)) tap.client ??= launched.id
    if (pending !== tap || launched === undefined || (source.id !== tap.client && !addressed && data.standalone !== true)) {
      reply?.postMessage(null)
      return
    }
  }
  const previous = tap.client
  if (previous !== undefined && previous !== source.id) {
    const original = await self.clients.get(previous)
    if (appWindow(original) || pending !== tap || tap.client !== previous) {
      reply?.postMessage(null)
      return
    }
  }
  tap.client = source.id
  if (addressed) tap.finish()
  else (reply ?? source).postMessage(tap.request)
}

self.addEventListener("message", event => {
  const { source, data } = event
  if (data === "snug-listening" || data?.type === "snug-listening") event.waitUntil(collect(event))
  else if (pending && source?.id === pending.client && data === pending.request.receipt) pending.finish()
})

function deliver(client, target, launch) {
  const request = { type: "snug-open", buffer: target.buffer, message: target.message, receipt: crypto.randomUUID() }
  pending?.finish()
  return new Promise(resolve => {
    function finish() {
      pending = undefined
      resolve()
    }
    pending = { client: client?.id, request, finish, launch }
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
  let timer
  const expiry = new Promise(resolve => { timer = setTimeout(resolve, 10000) })
  const launch = client ? undefined : Promise.race([self.clients.openWindow(home.href), expiry])
  const delivered = known ? deliver(client, target, launch) : undefined
  const tap = known ? pending : undefined
  try {
    const navigation = client ? client.focus().catch(() => undefined) : launch
    await Promise.race([Promise.all([navigation, delivered]), expiry])
  } finally {
    clearTimeout(timer)
    if (tap && pending === tap) tap.finish()
  }
}

self.addEventListener("push", (event) => {
  event.waitUntil(show(event))
})

self.addEventListener("notificationclick", (event) => {
  event.notification.close()
  event.waitUntil(open(event.notification.data))
})
