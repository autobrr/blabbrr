import { describe, expect, it } from "vitest"

import { createAlerts, type Device, type Permission, type PushPort, type Support } from "./alerts"

type Deferred<T> = { promise: Promise<T>; resolve: (value: T) => void; reject: (cause: Error) => void }

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void
  let reject!: (cause: Error) => void
  const promise = new Promise<T>((yes, no) => {
    resolve = yes
    reject = no
  })
  return { promise, resolve, reject }
}

function rig(start: { support?: Support; permission?: Permission; answer?: Permission; device?: string | null; serverKey?: string } = {}) {
  const log: string[] = []
  const serverKey = start.serverKey ?? "server-key"
  let permission = start.permission ?? "default"
  let subscribedWith: string | null = start.device === undefined ? null : start.device
  const saves: Array<Deferred<undefined>> = []
  const keys: Array<Deferred<string>> = []
  let holdKey = false
  let holdSave = false
  let dropping: Deferred<undefined> | undefined
  const device = (key: string): Device => ({
    serverKey: key,
    json: { endpoint: `https://push.example.invalid/${key}`, keys: { p256dh: "p", auth: "a" } },
    unsubscribe: () => {
      log.push("unsubscribe")
      subscribedWith = null
      return Promise.resolve()
    },
  })
  const port: PushPort = {
    support: () => start.support ?? "yes",
    permission: () => permission,
    askPermission: () => {
      log.push("ask")
      permission = start.answer ?? "granted"
      return Promise.resolve(permission)
    },
    current: () => Promise.resolve(subscribedWith === null ? null : device(subscribedWith)),
    subscribe: (key) => {
      log.push(`subscribe ${key}`)
      subscribedWith = key
      return Promise.resolve(device(key))
    },
  }
  const api = {
    pushKey: () => {
      if (holdKey) {
        const waiting = deferred<string>()
        keys.push(waiting)
        return waiting.promise.then(publicKey => ({ publicKey }))
      }
      return Promise.resolve({ publicKey: serverKey })
    },
    savePushDevice: (json: Device["json"]) => {
      log.push(`save ${json.endpoint}`)
      if (holdSave) {
        const waiting = deferred<undefined>()
        saves.push(waiting)
        return waiting.promise
      }
      return Promise.resolve(undefined)
    },
    dropPushDevice: (endpoint: string) => {
      log.push(`drop ${endpoint}`)
      return dropping?.promise ?? Promise.resolve(undefined)
    },
  }
  const alerts = createAlerts({ api, port })
  return {
    alerts,
    log,
    saves,
    keys,
    serverKey,
    holdDrop: () => (dropping = deferred<undefined>()),
    holdKeys: () => (holdKey = true),
    holdSaves: () => (holdSave = true),
    standing: () => alerts.getState().standing.kind,
  }
}

describe("alerts", () => {
  it.each<[Exclude<Support, "yes">]>([["insecure"], ["install"], ["browser"]])("says why this device cannot be notified: %s", async (why) => {
    const { alerts, log } = rig({ support: why })
    await alerts.refresh()
    expect(alerts.getState().standing).toEqual({ kind: "unsupported", why })
    await alerts.turnOn()
    expect(alerts.getState().standing).toEqual({ kind: "unsupported", why })
    expect(log).toEqual([])
  })

  it("starts off, and turning it on asks, subscribes with the server key and tells the server", async () => {
    const { alerts, log, standing } = rig()
    expect(standing()).toBe("checking")
    await alerts.refresh()
    expect(standing()).toBe("off")
    await alerts.turnOn()
    expect(log).toEqual(["ask", "subscribe server-key", "save https://push.example.invalid/server-key"])
    expect(alerts.getState()).toEqual({ standing: { kind: "on" }, busy: false, problem: null })
  })

  it("is busy while it turns on, and tells its listeners", async () => {
    const { alerts, saves, holdSaves } = rig()
    holdSaves()
    const seen: boolean[] = []
    alerts.subscribe(() => seen.push(alerts.getState().busy))
    const turning = alerts.turnOn()
    await Promise.resolve()
    expect(alerts.getState().busy).toBe(true)
    await expect.poll(() => saves.length).toBe(1)
    saves[0]!.resolve(undefined)
    await turning
    expect(alerts.getState().busy).toBe(false)
    expect(seen.at(0)).toBe(true)
    expect(seen.at(-1)).toBe(false)
  })

  it("shows blocked when the browser refuses, and subscribes nothing", async () => {
    const { alerts, log, standing } = rig({ answer: "denied" })
    await alerts.turnOn()
    expect(standing()).toBe("blocked")
    expect(log).toEqual(["ask"])
  })

  it("stays off when the question is closed without an answer", async () => {
    const { alerts, log, standing } = rig({ answer: "default" })
    await alerts.turnOn()
    expect(standing()).toBe("off")
    expect(alerts.getState().problem).toBeNull()
    expect(log).toEqual(["ask"])
  })

  it("undoes the browser subscription when the server does not take the device", async () => {
    const { alerts, log, saves, holdSaves } = rig()
    holdSaves()
    const turning = alerts.turnOn()
    await expect.poll(() => saves.length).toBe(1)
    saves[0]!.reject(new Error("The server cannot be reached."))
    await turning
    expect(alerts.getState()).toEqual({ standing: { kind: "off" }, busy: false, problem: "The server cannot be reached." })
    expect(log.at(-1)).toBe("unsubscribe")
  })

  it("tells the server again about a device that is already subscribed", async () => {
    const { alerts, log, standing } = rig({ permission: "granted", device: "server-key" })
    await alerts.refresh()
    expect(standing()).toBe("on")
    expect(log).toEqual(["save https://push.example.invalid/server-key"])
  })

  it("drops a subscription that was made for another server key", async () => {
    const { alerts, log, standing } = rig({ permission: "granted", device: "old-key" })
    await alerts.refresh()
    expect(standing()).toBe("off")
    expect(log).toEqual(["unsubscribe"])
  })

  it("shows blocked on a device whose permission was taken away", async () => {
    const { alerts, standing } = rig({ permission: "denied", device: "server-key" })
    await alerts.refresh()
    expect(standing()).toBe("blocked")
  })

  it("turning it off unsubscribes and tells the server", async () => {
    const { alerts, log, standing } = rig({ permission: "granted", device: "server-key" })
    await alerts.refresh()
    log.length = 0
    await alerts.turnOff()
    expect(standing()).toBe("off")
    expect(log).toEqual(["unsubscribe", "drop https://push.example.invalid/server-key"])
  })

  it("keeps the pending choice when Settings reopens before a subscription starts", async () => {
    const { alerts, keys, holdKeys, log, serverKey } = rig()
    await alerts.refresh()
    holdKeys()
    const turning = alerts.turnOn()
    await expect.poll(() => keys.length).toBe(1)
    await alerts.refresh()
    const pending = alerts.getState()
    keys[0]!.resolve(serverKey)
    await turning
    expect(pending).toEqual({ standing: { kind: "off" }, busy: true, problem: null })
    expect(alerts.getState()).toEqual({ standing: { kind: "on" }, busy: false, problem: null })
    expect(log).toEqual(["ask", "subscribe server-key", "save https://push.example.invalid/server-key"])
  })

  it("does not register twice or lose the error when Settings reopens during a save", async () => {
    const { alerts, saves, holdSaves, log } = rig()
    await alerts.refresh()
    holdSaves()
    const turning = alerts.turnOn()
    await expect.poll(() => saves.length).toBe(1)
    const checking = alerts.refresh()
    saves[0]!.reject(new Error("Offline"))
    await turning
    for (const extra of saves.slice(1)) extra.resolve(undefined)
    await checking
    expect(alerts.getState()).toEqual({ standing: { kind: "off" }, busy: false, problem: "Offline" })
    expect(log).toEqual(["ask", "subscribe server-key", "save https://push.example.invalid/server-key", "unsubscribe"])
  })

  it("stays busy when Settings reopens while the server removes this device", async () => {
    const { alerts, log, holdDrop } = rig({ permission: "granted", device: "server-key" })
    await alerts.refresh()
    log.length = 0
    const removal = holdDrop()
    const turning = alerts.turnOff()
    await expect.poll(() => log.at(-1)).toBe("drop https://push.example.invalid/server-key")
    await alerts.refresh()
    const pending = alerts.getState()
    removal.resolve(undefined)
    await turning
    expect(pending).toEqual({ standing: { kind: "on" }, busy: true, problem: null })
    expect(alerts.getState()).toEqual({ standing: { kind: "off" }, busy: false, problem: null })
    expect(log).toEqual(["unsubscribe", "drop https://push.example.invalid/server-key"])
  })

  it("does not let a slow check put the state back after it was turned on", async () => {
    const { alerts, keys, holdKeys, standing, serverKey } = rig({ permission: "granted", device: "old-key" })
    holdKeys()
    const checking = alerts.refresh()
    await expect.poll(() => keys.length).toBe(1)
    const turning = alerts.turnOn()
    await expect.poll(() => keys.length).toBe(2)
    keys[1]!.resolve(serverKey)
    await turning
    expect(standing()).toBe("on")
    keys[0]!.resolve(serverKey)
    await checking
    expect(standing()).toBe("on")
  })
})
