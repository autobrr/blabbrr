import { act } from "react"
import { createRoot } from "react-dom/client"
import { describe, expect, it } from "vitest"

import type { NetworkStatus } from "@/protocol"

import { initialOf } from "@/core/presentation"
import { NetworkMark } from "./NetworkMark"

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

const network = (fields: Partial<NetworkStatus>): NetworkStatus => ({ id: 7, name: "Redacted", phase: "ready", nick: "me", muted: false, revision: 1, ...fields })

function show(status: NetworkStatus) {
  const host = document.createElement("div")
  const root = createRoot(host)
  act(() => root.render(<NetworkMark network={status} />))
  return { host, again: (next: NetworkStatus) => act(() => root.render(<NetworkMark network={next} />)), stop: () => act(() => root.unmount()) }
}

describe("a network mark", () => {
  it("is the first letter or digit of the name when the network has no icon", () => {
    expect(initialOf("redacted")).toBe("R")
    expect(initialOf("#1337x")).toBe("1")
    expect(initialOf("øresund")).toBe("Ø")
    expect(initialOf("***")).toBe("?")
    const { host, stop } = show(network({}))
    expect(host.textContent).toBe("R")
    expect(host.querySelector("img")).toBeNull()
    stop()
  })

  it("shows the website icon by its version, and its tone for the tile behind it", () => {
    const { host, stop } = show(network({ icon: "a1b2c3d4e5f6", iconTone: "dark" }))
    const image = host.querySelector("img")
    expect(image?.getAttribute("src")).toBe("api/networks/7/icon?v=a1b2c3d4e5f6")
    expect(host.querySelector(".network-mark")?.getAttribute("data-tone")).toBe("dark")
    expect(host.textContent).toBe("")
    stop()
  })

  it("falls back to the letter when the icon fails to load, and tries a newer icon again", () => {
    const { host, again, stop } = show(network({ icon: "a1b2c3d4e5f6" }))
    act(() => {
      host.querySelector("img")?.dispatchEvent(new Event("error"))
    })
    expect(host.querySelector("img")).toBeNull()
    expect(host.textContent).toBe("R")
    again(network({ icon: "0f0f0f0f0f0f" }))
    expect(host.querySelector("img")?.getAttribute("src")).toBe("api/networks/7/icon?v=0f0f0f0f0f0f")
    stop()
  })
})
