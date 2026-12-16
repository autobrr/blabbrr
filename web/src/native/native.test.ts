// @vitest-environment node
import { describe, expect, it } from "vitest"

import type { Message } from "@/protocol"
import { messagesOf, type Timeline } from "@/core/timeline"

import { createClient } from "./client"

const env = (globalThis as { process?: { env: Record<string, string | undefined> } }).process?.env ?? {}
const root = env.BLABBRR__URL?.replace(/\/$/, "")
const owner = { username: env.BLABBRR__E2E_USER ?? "e2e", password: env.BLABBRR__E2E_PASSWORD ?? "correct horse battery" }

function cookieJar(fetcher: typeof fetch): typeof fetch {
  const jar = new Map<string, string>()
  return async (input, init) => {
    const headers = new Headers(init?.headers)
    if (jar.size > 0) {
      headers.set("Cookie", [...jar].map(([name, value]) => `${name}=${value}`).join("; "))
    }
    const response = await fetcher(input, { ...init, headers })
    for (const cookie of response.headers.getSetCookie()) {
      const [pair = ""] = cookie.split(";")
      const split = pair.indexOf("=")
      jar.set(pair.slice(0, split).trim(), pair.slice(split + 1).trim())
    }
    return response
  }
}

async function until<T>(test: () => T | null | undefined | false, label: string, limitMs = 20_000): Promise<T> {
  const deadline = Date.now() + limitMs
  for (;;) {
    const value = test()
    if (value !== null && value !== undefined && value !== false) {
      return value
    }
    if (Date.now() > deadline) {
      throw new Error(`gave up waiting for ${label}`)
    }
    await new Promise((resolve) => setTimeout(resolve, 50))
  }
}

describe.skipIf(root === undefined)("a client with no browser, against the blabbrr at BLABBRR__URL", () => {
  it("opens a channel, sends, hears live lines and jumps back in history with the same session as the web app", async () => {
    expect("document" in globalThis).toBe(false)
    const { api, session } = createClient({
      root: root ?? "",
      fetch: cookieJar(globalThis.fetch),
      visible: () => true,
      onShow: () => () => undefined,
      onNetworkChange: () => () => undefined,
    })
    session.start()
    try {
      const gate = await until(() => (session.getState().auth === "checking" ? null : session.getState().auth), "the server to say who is signed in")
      if (gate === "setup") {
        await session.setUp(owner)
      } else if (gate === "locked") {
        await session.signIn({ ...owner, rememberMe: false })
      }
      expect(session.getState().auth).toBe("open")
      const timelineOf = (): [number, Timeline] | null => {
        const state = session.getState()
        const timeline = state.active === null ? undefined : state.timelines.get(state.active)
        return state.active !== null && timeline?.status === "ready" && messagesOf(timeline).length > 0 ? [state.active, timeline] : null
      }
      const [buffer, first] = await until(timelineOf, "the first channel to show its newest page")
      expect(session.getState().link).toBe("live")

      const text = `sent by a client with no browser ${Date.now()}`
      session.send(buffer, { text, quote: "never" })
      const sent = await until(() => messagesOf(timelineOf()?.[1] ?? first).find((message) => message.text === text && message.self), "the server's copy of the sent line")
      expect(sent.id).toBeGreaterThan(0)

      const heard = await until(() => messagesOf(timelineOf()?.[1] ?? first).find((message) => message.id > sent.id && !message.self), "a live line from someone else", 30_000)
      expect(heard.buffer).toBe(buffer)

      const shown = new Set(messagesOf(timelineOf()?.[1] ?? first).map((message) => message.id))
      let before: number | null = null
      let old: Message | undefined
      for (let pages = 0; old === undefined && pages < 20; pages++) {
        const result = await api.search("the", buffer, before)
        old = result.hits.find((hit) => !shown.has(hit.id))
        if (result.next === undefined) {
          break
        }
        before = result.next
      }
      expect(old, "a line with \"the\" that is not on screen").toBeDefined()
      session.jump(buffer, old?.id ?? 0)
      const landed = await until(() => {
        const timeline = session.getState().timelines.get(buffer)
        return timeline?.status === "ready" && messagesOf(timeline).some((message) => message.id === old?.id) ? timeline : null
      }, "the jump to an old line")
      expect(messagesOf(landed).length).toBeGreaterThan(1)
    } finally {
      session.stop()
    }
  }, 60_000)
})
