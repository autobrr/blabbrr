import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { openStream, type StreamFrame } from "./stream"

describe("a held stream", () => {
  beforeEach(() => { vi.useFakeTimers() })
  afterEach(() => { vi.useRealTimers() })

  function rig() {
    const opened: Map<string, (frame: StreamFrame) => void>[] = []
    const holds: (() => void)[] = []
    let holding = true
    let changeNetwork = () => {}
    const stream = openStream({
      hold: () => holding ? new Promise<void>((resolve) => holds.push(resolve)) : undefined,
      onEvent: () => {},
      onStatus: () => {},
    }, {
      open: () => {
        const listeners = new Map<string, (frame: StreamFrame) => void>()
        opened.push(listeners)
        return { addEventListener: (type, listener) => listeners.set(type, listener), close: () => {} }
      },
      visible: () => true,
      onShow: () => () => {},
      onNetworkChange: (listener) => {
        changeNetwork = listener
        return () => {}
      },
    })
    const release = async () => {
      holding = false
      for (const resolve of holds.splice(0)) resolve()
      await vi.advanceTimersByTimeAsync(0)
    }
    return { stream, opened, holds, release, hold: () => { holding = true }, changeNetwork: () => changeNetwork() }
  }

  it("opens once whatever held it has settled", async () => {
    const { opened, release } = rig()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(opened).toHaveLength(0)
    await release()
    expect(opened).toHaveLength(1)
  })

  it("asks again before every reconnect and opens a single connection", async () => {
    const { opened, holds, release, hold, changeNetwork } = rig()
    await release()
    hold()
    opened[0]?.get("error")?.({ type: "error", data: null })
    await vi.advanceTimersByTimeAsync(1_000)
    changeNetwork()
    await vi.advanceTimersByTimeAsync(1_000)
    expect(holds).toHaveLength(2)
    expect(opened).toHaveLength(1)
    await release()
    expect(opened).toHaveLength(2)
  })

  it("never opens after it was closed", async () => {
    const { stream, opened, release } = rig()
    stream.close()
    await release()
    expect(opened).toHaveLength(0)
  })
})
