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
  let previous = first
  session.subscribe(() => {
    const { notification } = session.getState()
    if (notification === previous) return
    previous = notification
    const url = new URL(location.href)
    if (notification) {
      url.searchParams.set("buffer", String(notification.buffer))
      url.searchParams.set("message", String(notification.message))
    } else {
      url.searchParams.delete("buffer")
      url.searchParams.delete("message")
    }
    if (url.href !== location.href) history.replaceState(history.state, "", url)
  })
  if (first !== null) session.queueNotification(first.buffer, first.message)
  const worker = "serviceWorker" in navigator ? navigator.serviceWorker : null
  let received: string | undefined
  const receive = (data: unknown, source: MessageEventSource | null) => {
    const asked = openRequest.safeParse(data)
    if (!asked.success) return
    const { buffer, message, receipt } = asked.data
    if (receipt === undefined || receipt !== received) {
      received = receipt
      session.queueNotification(buffer, message)
    }
    if (receipt !== undefined) source?.postMessage(receipt)
  }
  worker?.addEventListener("message", event => receive(event.data, event.source))
  const standalone = matchMedia("(display-mode: standalone)").matches
  worker?.controller?.postMessage({ type: "snug-listening", ...first, standalone })

  let cancel: (() => void) | undefined
  const report = () => {
    cancel?.()
    const focused = document.visibilityState === "visible" && document.hasFocus()
    const controller = worker?.controller
    const { active, buffers } = session.getState()
    if (!focused || !controller || !buffers.some(entry => entry.id === active && entry.unread > 0)) {
      session.attend(focused)
      return
    }
    const { port1, port2 } = new MessageChannel()
    const resume = (data?: unknown) => {
      cancel?.()
      if (data) receive(data, controller)
      session.attend(true)
    }
    const timer = setTimeout(resume, 500)
    cancel = () => {
      clearTimeout(timer)
      port1.close()
      cancel = undefined
    }
    port1.onmessage = event => resume(event.data)
    controller.postMessage("snug-listening", [port2])
  }
  report()
  document.addEventListener("visibilitychange", report)
  window.addEventListener("focus", report)
  window.addEventListener("blur", report)
}
