// @vitest-environment node
import { describe, expect, it } from "vitest"

import type { StreamFrame } from "@/core/transport"

import { fetchEventSource } from "./sse"

function streamOf(chunks: readonly string[]): { fetch: typeof fetch; asked: string[]; finish: () => void } {
  const asked: string[] = []
  let finish: () => void = () => undefined
  const fake = (input: string | URL | Request) => {
    asked.push(input instanceof Request ? input.url : input.toString())
    const encoder = new TextEncoder()
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        for (const chunk of chunks) {
          controller.enqueue(encoder.encode(chunk))
        }
        finish = () => controller.close()
      },
    })
    return Promise.resolve(new Response(body, { headers: { "Content-Type": "text/event-stream" } }))
  }
  return { fetch: fake, asked, finish: () => finish() }
}

async function settle() {
  for (let turn = 0; turn < 20; turn++) {
    await new Promise((resolve) => setTimeout(resolve, 0))
  }
}

describe("an event stream over fetch, for a client with no browser", () => {
  it("runs where there is no browser", () => {
    expect("document" in globalThis).toBe(false)
    expect("EventSource" in globalThis).toBe(false)
  })

  it("hands each named event to its listeners, also when a chunk ends in the middle of a line", async () => {
    const server = streamOf(["event: snap", "shot\ndata: {\"head\"", ":1}\n\n: a comment\r\nevent: network\r\ndata: one\r\ndata: two\r\n\r\n", ": ping\n\n", "data: plain\n\n"])
    const open = fetchEventSource("https://blabbrr.example.invalid", server.fetch)
    const seen: StreamFrame[] = []
    const source = open("/api/events?after=7")
    for (const type of ["snapshot", "network", "message"]) {
      source.addEventListener(type, (frame) => seen.push(frame))
    }
    await settle()
    expect(server.asked).toEqual(["https://blabbrr.example.invalid/api/events?after=7"])
    expect(seen).toEqual([
      { type: "snapshot", data: "{\"head\":1}" },
      { type: "network", data: "one\ntwo" },
      { type: "message", data: "plain" },
    ])
  })

  it("says so with an error when the server ends the stream, so that the stream reconnects", async () => {
    const server = streamOf(["data: last\n\n"])
    const source = fetchEventSource("", server.fetch)("/api/events")
    const errors: StreamFrame[] = []
    source.addEventListener("error", (frame) => errors.push(frame))
    await settle()
    expect(errors).toHaveLength(0)
    server.finish()
    await settle()
    expect(errors).toHaveLength(1)
  })

  it("stays quiet after it is closed", async () => {
    const server = streamOf([])
    const source = fetchEventSource("", server.fetch)("/api/events")
    const seen: StreamFrame[] = []
    source.addEventListener("error", (frame) => seen.push(frame))
    await settle()
    source.close()
    server.finish()
    await settle()
    expect(seen).toHaveLength(0)
  })
})
