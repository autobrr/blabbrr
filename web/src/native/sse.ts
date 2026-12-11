import type { EventSourceLike, StreamFrame } from "@/core/transport"

type Listener = (frame: StreamFrame) => void

export function fetchEventSource(root: string, fetcher: typeof fetch): (path: string) => EventSourceLike {
  return (path) => {
    const listeners = new Map<string, Set<Listener>>()
    const controller = new AbortController()
    let closed = false

    const emit = (type: string, data: unknown) => {
      if (closed) {
        return
      }
      for (const listener of listeners.get(type) ?? []) {
        listener({ type, data })
      }
    }

    const follow = async () => {
      const response = await fetcher(`${root}${path}`, { headers: { Accept: "text/event-stream" }, signal: controller.signal })
      if (!response.ok || response.body === null) {
        return
      }
      const reader = response.body.getReader()
      const decoder = new TextDecoder()
      let pending = ""
      let type = "message"
      let data: string[] = []
      for (;;) {
        const { value, done } = await reader.read()
        if (done) {
          return
        }
        pending += decoder.decode(value, { stream: true })
        const lines = pending.split("\n")
        pending = lines.pop() ?? ""
        for (const raw of lines) {
          const line = raw.endsWith("\r") ? raw.slice(0, -1) : raw
          if (line === "") {
            if (data.length > 0) {
              emit(type, data.join("\n"))
            }
            type = "message"
            data = []
            continue
          }
          if (line.startsWith(":")) {
            continue
          }
          const colon = line.indexOf(":")
          const field = colon === -1 ? line : line.slice(0, colon)
          const value = colon === -1 ? "" : line.slice(colon + 1).replace(/^ /, "")
          if (field === "event") {
            type = value
          } else if (field === "data") {
            data.push(value)
          }
        }
      }
    }

    follow().then(
      () => emit("error", null),
      () => emit("error", null),
    )

    return {
      addEventListener(type, listener) {
        const known = listeners.get(type) ?? new Set<Listener>()
        known.add(listener)
        listeners.set(type, known)
      },
      close() {
        closed = true
        controller.abort()
      },
    }
  }
}
