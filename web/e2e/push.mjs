import { createDecipheriv, createECDH, createPublicKey, hkdfSync, randomBytes, verify } from "node:crypto"

import { activeWorker } from "./browser.mjs"

function stubPushManager(device) {
  const storeKey = "e2e.push.serverKey"
  const fromBase64Url = (text) => Uint8Array.from(atob(text.replaceAll("-", "+").replaceAll("_", "/")), (char) => char.charCodeAt(0))
  const toBase64Url = (bytes) => btoa(String.fromCharCode(...new Uint8Array(bytes))).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "")
  const made = (serverKey) => ({
    endpoint: device.endpoint,
    options: { applicationServerKey: fromBase64Url(serverKey).buffer, userVisibleOnly: true },
    toJSON: () => device,
    unsubscribe: () => {
      localStorage.removeItem(storeKey)
      return Promise.resolve(true)
    },
  })
  PushManager.prototype.getSubscription = () => {
    const serverKey = localStorage.getItem(storeKey)
    return Promise.resolve(serverKey === null ? null : made(serverKey))
  }
  PushManager.prototype.subscribe = (options) => {
    const serverKey = toBase64Url(options.applicationServerKey)
    localStorage.setItem(storeKey, serverKey)
    return Promise.resolve(made(serverKey))
  }
}

export function makePhone(endpoint) {
  const key = createECDH("prime256v1")
  key.generateKeys()
  const auth = randomBytes(16)
  const device = { endpoint, keys: { p256dh: key.getPublicKey().toString("base64url"), auth: auth.toString("base64url") } }
  return {
    device,
    install: (context) => context.addInitScript(stubPushManager, device),
    read(body) {
      const salt = body.subarray(0, 16)
      const keyLength = body.readUInt8(20)
      const sender = body.subarray(21, 21 + keyLength)
      const sealed = body.subarray(21 + keyLength)
      const shared = key.computeSecret(sender)
      const context = Buffer.concat([Buffer.from("WebPush: info\0"), key.getPublicKey(), sender])
      const secret = Buffer.from(hkdfSync("sha256", shared, auth, context, 32))
      const contentKey = Buffer.from(hkdfSync("sha256", secret, salt, Buffer.from("Content-Encoding: aes128gcm\0"), 16))
      const nonce = Buffer.from(hkdfSync("sha256", secret, salt, Buffer.from("Content-Encoding: nonce\0"), 12))
      const opener = createDecipheriv("aes-128-gcm", contentKey, nonce)
      opener.setAuthTag(sealed.subarray(sealed.length - 16))
      const padded = Buffer.concat([opener.update(sealed.subarray(0, sealed.length - 16)), opener.final()])
      return padded.subarray(0, padded.lastIndexOf(2)).toString("utf8")
    },
  }
}

export function readVapid(header) {
  const parts = /^vapid t=([^,\s]+),\s*k=(\S+)$/.exec(header ?? "")
  if (parts === null) {
    return null
  }
  const [, token, key] = parts
  const [head, claims, signature] = token.split(".")
  if (signature === undefined) {
    return null
  }
  const point = Buffer.from(key, "base64url")
  const signer = createPublicKey({
    format: "jwk",
    key: { kty: "EC", crv: "P-256", x: point.subarray(1, 33).toString("base64url"), y: point.subarray(33, 65).toString("base64url") },
  })
  return {
    key,
    signed: verify("sha256", Buffer.from(`${head}.${claims}`), { key: signer, dsaEncoding: "ieee-p1363" }, Buffer.from(signature, "base64url")),
    claims: JSON.parse(Buffer.from(claims, "base64url").toString("utf8")),
  }
}

export async function workerOf(context, page, origin) {
  const cdp = await context.newCDPSession(page)
  const registration = new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("no service worker registration was reported")), 10_000)
    const look = (event) => {
      const found = event.registrations.find((entry) => !entry.isDeleted && `${origin}/`.startsWith(entry.scopeURL))
      if (found !== undefined) {
        clearTimeout(timer)
        cdp.off("ServiceWorker.workerRegistrationUpdated", look)
        resolve(found)
      }
    }
    cdp.on("ServiceWorker.workerRegistrationUpdated", look)
  })
  await cdp.send("ServiceWorker.enable")
  const { registrationId } = await registration
  const { script } = await activeWorker(page)
  const worker = context.serviceWorkers().find((entry) => entry.url() === script)
  if (!worker) throw new Error("the controlling service worker cannot be reached")

  async function deliver(type, dispatch) {
    let timer
    const timeout = new Promise((_, reject) => {
      timer = setTimeout(() => reject(new Error("The worker did not finish " + type)), 5000)
    })
    try {
      return await Promise.race([dispatch(), timeout])
    } finally {
      clearTimeout(timer)
    }
  }

  async function push(data) {
    const delivery = await worker.evaluateHandle(() => {
      const pending = Promise.withResolvers()
      const work = []
      const extend = PushEvent.prototype.waitUntil
      PushEvent.prototype.waitUntil = function (task) {
        extend.call(this, task)
        work.push(task)
      }
      self.addEventListener("push", () => {
        delete PushEvent.prototype.waitUntil
        if (!work.length) pending.reject(new Error("The worker did not handle push"))
        else pending.resolve(Promise.all(work))
      }, { once: true })
      return { done: pending.promise }
    })
    try {
      await cdp.send("ServiceWorker.deliverPushMessage", { origin, registrationId, data })
      await delivery.evaluate(({ done }) => done)
    } finally {
      await delivery.dispose()
    }
  }

  async function tap(openWindow, returnClient) {
    const launch = openWindow && await worker.evaluateHandle(returnClient => {
      const { promise, resolve } = Promise.withResolvers()
      const opened = Promise.withResolvers()
      self.clients.openWindow = async (url) => {
        resolve(url)
        return returnClient ? opened.promise : null
      }
      return { promise, opened }
    }, returnClient)
    const activate = () => worker.evaluate(async () => {
      const [notification] = await self.registration.getNotifications()
      if (!notification) throw new Error("No notification to tap")
      const event = new NotificationEvent("notificationclick", { notification })
      const work = []
      event.waitUntil = (task) => { work.push(task) }
      self.dispatchEvent(event)
      if (!work.length) throw new Error("The worker did not handle notificationclick")
      await Promise.all(work)
    })
    if (!launch) return activate()
    try {
      const bind = url => launch.evaluate(async ({ opened }, url) => {
        const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true })
        const client = windows.find(window => window.url === url)
        if (!client) throw new Error("Missing launched window at " + url)
        opened.resolve(client)
      }, url)
      await Promise.all([activate(), launch.evaluate(({ promise }) => promise).then(url => openWindow(url, bind))])
    } finally {
      await worker.evaluate(() => { delete self.clients.openWindow })
      await launch.dispose()
    }
  }

  return {
    push: (data) => deliver("push", () => push(data)),
    tap: (openWindow, { returnClient = false } = {}) => deliver("notificationclick", () => tap(openWindow, returnClient)),
    shown: () =>
      page.evaluate(async () => {
        const [first] = await (await navigator.serviceWorker.ready).getNotifications()
        return first ? { title: first.title, body: first.body, tag: first.tag, data: first.data } : null
      }),
    left: () => page.evaluate(async () => (await (await navigator.serviceWorker.ready).getNotifications()).length),
    dismiss: () =>
      page.evaluate(async () => {
        for (const note of await (await navigator.serviceWorker.ready).getNotifications()) {
          note.close()
        }
      }),
  }
}
