import type { Device, PushPort } from "@/core/alerts"
import type { Session } from "@/core/session"
import { openRequest } from "@/protocol"

const readyLimitMs = 5000

function toBase64Url(buffer: ArrayBuffer | null): string | null {
  if (buffer === null) {
    return null
  }
  let binary = ""
  for (const byte of new Uint8Array(buffer)) {
    binary += String.fromCharCode(byte)
  }
  return btoa(binary).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "")
}

function fromBase64Url(text: string): Uint8Array<ArrayBuffer> {
  const binary = atob(text.replaceAll("-", "+").replaceAll("_", "/"))
  const bytes = new Uint8Array(binary.length)
  for (let index = 0; index < binary.length; index++) {
    bytes[index] = binary.charCodeAt(index)
  }
  return bytes
}

async function registration(): Promise<ServiceWorkerRegistration> {
  const ready = await Promise.race([
    navigator.serviceWorker.ready,
    new Promise<null>((resolve) => {
      setTimeout(() => resolve(null), readyLimitMs)
    }),
  ])
  if (ready === null) {
    throw new Error("blabbrr is still installing itself on this device. Try again in a moment.")
  }
  return ready
}

function describe(subscription: PushSubscription): Device {
  const keys = subscription.toJSON().keys ?? {}
  return {
    serverKey: toBase64Url(subscription.options.applicationServerKey),
    json: { endpoint: subscription.endpoint, keys: { p256dh: keys.p256dh ?? "", auth: keys.auth ?? "" } },
    unsubscribe: async () => {
      await subscription.unsubscribe()
    },
  }
}

export function browserPushPort(): PushPort {
  return {
    support() {
      if (!window.isSecureContext) {
        return "insecure"
      }
      if ("serviceWorker" in navigator && "PushManager" in window && "Notification" in window) {
        return "yes"
      }
      const apple = /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.userAgent.includes("Macintosh") && navigator.maxTouchPoints > 1)
      return apple && !matchMedia("(display-mode: standalone)").matches ? "install" : "browser"
    },
    permission: () => Notification.permission,
    askPermission: () => Notification.requestPermission(),
    async current() {
      const subscription = await (await registration()).pushManager.getSubscription()
      return subscription === null ? null : describe(subscription)
    },
    async subscribe(serverKey) {
      const manager = (await registration()).pushManager
      const existing = await manager.getSubscription()
      if (existing !== null && toBase64Url(existing.options.applicationServerKey) !== serverKey) {
        await existing.unsubscribe()
      }
      return describe(await manager.subscribe({ userVisibleOnly: true, applicationServerKey: fromBase64Url(serverKey) }))
    },
  }
}

export function openTarget(search: string): { buffer: number; message: number } | null {
  const query = new URLSearchParams(search)
  const parsed = openRequest.safeParse({ type: "snug-open", buffer: Number(query.get("buffer")), message: Number(query.get("message")) })
  return parsed.success ? { buffer: parsed.data.buffer, message: parsed.data.message } : null
}

export function followNotifications(session: Session, first: ReturnType<typeof openTarget>) {
  if (first !== null) {
    session.queueNotification(first.buffer, first.message)
    const url = new URL(location.href)
    url.searchParams.delete("buffer")
    url.searchParams.delete("message")
    history.replaceState(history.state, "", url)
  }
  if ("serviceWorker" in navigator) {
    let received: string | undefined
    navigator.serviceWorker.addEventListener("message", (event) => {
      const asked = openRequest.safeParse(event.data)
      if (!asked.success) return
      const { buffer, message, receipt } = asked.data
      if (receipt !== undefined) {
        event.source?.postMessage(receipt)
        if (receipt === received) return
        received = receipt
      }
      session.queueNotification(buffer, message)
    })
    navigator.serviceWorker.controller?.postMessage(first === null ? "snug-listening" : { type: "snug-listening", ...first })
  }
}
