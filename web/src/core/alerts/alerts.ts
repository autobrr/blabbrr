export type PushDeviceJson = { readonly endpoint: string; readonly keys: { readonly p256dh: string; readonly auth: string } }

export type Support = "yes" | "insecure" | "install" | "browser"

export type Permission = "default" | "granted" | "denied"

export type Device = {
  readonly serverKey: string | null
  readonly json: PushDeviceJson
  readonly unsubscribe: () => Promise<void>
}

export type PushPort = {
  readonly support: () => Support
  readonly permission: () => Permission
  readonly askPermission: () => Promise<Permission>
  readonly current: () => Promise<Device | null>
  readonly subscribe: (serverKey: string) => Promise<Device>
}

export type PushApi = {
  readonly pushKey: () => Promise<{ readonly publicKey: string }>
  readonly savePushDevice: (device: PushDeviceJson) => Promise<undefined>
  readonly dropPushDevice: (endpoint: string) => Promise<undefined>
}

export type Standing =
  | { readonly kind: "checking" }
  | { readonly kind: "unsupported"; readonly why: Exclude<Support, "yes"> }
  | { readonly kind: "blocked" }
  | { readonly kind: "off" }
  | { readonly kind: "on" }

export type AlertsState = { readonly standing: Standing; readonly busy: boolean; readonly problem: string | null }

export type Alerts = {
  readonly getState: () => AlertsState
  readonly subscribe: (listener: () => void) => () => void
  readonly refresh: () => Promise<void>
  readonly turnOn: () => Promise<void>
  readonly turnOff: () => Promise<void>
}

const on: Standing = { kind: "on" }
const off: Standing = { kind: "off" }

function reason(cause: unknown, fallback: string): string {
  return cause instanceof Error && cause.message !== "" ? cause.message : fallback
}

export function createAlerts({ api, port }: { readonly api: PushApi; readonly port: PushPort }): Alerts {
  const listeners = new Set<() => void>()
  let state: AlertsState = { standing: { kind: "checking" }, busy: false, problem: null }
  let turn = 0

  const set = (next: AlertsState) => {
    state = next
    for (const listener of listeners) {
      listener()
    }
  }
  const settle = (mine: number, standing: Standing, problem: string | null = null) => {
    if (mine === turn) {
      set({ standing, busy: false, problem })
    }
  }
  const fixed = (): Standing | null => {
    const support = port.support()
    if (support !== "yes") {
      return { kind: "unsupported", why: support }
    }
    return port.permission() === "denied" ? { kind: "blocked" } : null
  }

  return {
    getState: () => state,
    subscribe(listener) {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    async refresh() {
      if (state.busy) {
        return
      }
      const mine = ++turn
      const decided = fixed()
      if (decided !== null) {
        settle(mine, decided)
        return
      }
      let device: Device | null = null
      try {
        device = await port.current()
        if (device === null) {
          settle(mine, off)
          return
        }
        const { publicKey } = await api.pushKey()
        if (mine !== turn) {
          return
        }
        if (device.serverKey !== publicKey) {
          await device.unsubscribe()
          settle(mine, off)
          return
        }
        await api.savePushDevice(device.json)
        settle(mine, on)
      } catch {
        settle(mine, device === null ? off : on)
      }
    },
    async turnOn() {
      const mine = ++turn
      const decided = fixed()
      if (decided !== null) {
        settle(mine, decided)
        return
      }
      set({ ...state, busy: true, problem: null })
      let device: Device | null = null
      try {
        const permission = await port.askPermission()
        if (permission !== "granted") {
          settle(mine, permission === "denied" ? { kind: "blocked" } : off)
          return
        }
        device = await port.subscribe((await api.pushKey()).publicKey)
        await api.savePushDevice(device.json)
        settle(mine, on)
      } catch (cause) {
        await device?.unsubscribe().catch(() => undefined)
        settle(mine, off, reason(cause, "Notifications could not be turned on."))
      }
    },
    async turnOff() {
      const mine = ++turn
      set({ ...state, busy: true, problem: null })
      try {
        const device = await port.current()
        if (device !== null) {
          await device.unsubscribe()
          await api.dropPushDevice(device.json.endpoint).catch(() => undefined)
        }
        settle(mine, off)
      } catch (cause) {
        settle(mine, on, reason(cause, "Notifications could not be turned off."))
      }
    },
  }
}
