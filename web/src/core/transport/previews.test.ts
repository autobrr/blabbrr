import { expect, it } from "vitest"

import { createApi } from "./http"

it("queues extra previews, skips cancelled links and frees a slot after a miss", async () => {
  const started: string[] = []
  const first = Promise.withResolvers<undefined>()
  const api = createApi({
    exchange: async (_method, path) => {
      const link = new URL(path, "https://chat.test").searchParams.get("link")
      if (!link) throw new Error(path)
      started.push(link)
      await first.promise
      if (link.endsWith("/1")) return { status: 404, payload: {} }
      return { status: 200, payload: { link, site: "trail.test", kind: "page", title: "Trail map" } }
    },
  })
  const cancel = new AbortController()
  const urls = [1, 2, 3, 4, 5].map(i => `https://trail.test/${i}`)
  const pending = urls.map((url, i) => api.linkPreview(3, url, i === 3 ? cancel.signal : undefined))
  const results = Promise.allSettled(pending)
  cancel.abort()
  first.resolve(undefined)
  expect(started).toEqual(urls.slice(0, 3))
  expect((await results).map(result => result.status)).toEqual(["rejected", "fulfilled", "fulfilled", "rejected", "fulfilled"])
  expect(started).toEqual([...urls.slice(0, 3), urls[4]])
})
