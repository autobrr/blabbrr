import { ApiError } from "../transport"

type Cancel = () => void

const idleMs = 120_000
const renewMs = 60_000
const leaseMs = 150_000
const retryMs = 10_000

export type DeviceActivity = "input" | "active" | "idle"

type Options = {
  readonly report: (connection: string, active: boolean) => Promise<void>
  readonly later: (run: () => void, delayMs: number) => Cancel
  readonly now: () => number
}

export function createActivity({ report, later, now }: Options) {
  let connection: string | null = null
  let active = false
  let believedUntil = 0
  let sending = false
  let lastInput = 0
  let expiry: Cancel | undefined
  let renewal: Cancel | undefined

  const send = () => {
    renewal?.()
    renewal = undefined
    if (connection === null || sending || (!active && now() >= believedUntil)) return
    const target = connection
    const value = active
    sending = true
    if (value) believedUntil = now() + leaseMs
    const settle = (delivered: boolean, closed: boolean) => {
      sending = false
      if (closed && connection === target) connection = null
      if (delivered && !value && connection === target) believedUntil = 0
      if (connection !== target || active !== value) send()
      else if (active) renewal = later(send, renewMs)
      else if (!delivered) renewal = later(send, retryMs)
    }
    report(target, value).then(() => settle(true, false), (error: unknown) => settle(false, error instanceof ApiError && error.status === 404))
  }

  const become = (next: boolean) => {
    if (active === next) return
    active = next
    send()
  }

  const expire = () => {
    const left = lastInput + idleMs - now()
    expiry = left > 0 ? later(expire, left) : undefined
    if (left <= 0) become(false)
  }

  return {
    connect(next: string | null) {
      if (next === connection) return
      connection = next
      believedUntil = 0
      send()
    },
    note: (activity: DeviceActivity) => {
      if (activity === "input") {
        lastInput = now()
        expiry ??= later(expire, idleMs)
      } else {
        expiry?.()
        expiry = undefined
      }
      become(activity !== "idle")
    },
  }
}
