import { expect, it } from "vitest"

import { createApi } from "./http"

it("rejects cancelled previews while all slots are busy and admits the next link after a miss", async () => {
  const started: string[] = []
  const first = Promise.withResolvers<undefined>()
  const others = Promise.withResolvers<undefined>()
  const api = createApi({
    exchange: async (_method, path) => {
      const link = new URL(path, "https://chat.test").searchParams.get("link")
      if (!link) throw new Error(path)
      started.push(link)
      if (link.endsWith("/1")) {
        await first.promise
        return { status: 404, payload: {} }
      }
      if (!link.endsWith("/5")) await others.promise
      return { status: 200, payload: { link, site: "trail.test", kind: "page", title: "Trail map" } }
    },
  })
  const cancel = new AbortController()
  const urls = [1, 2, 3, 4, 5].map(i => `https://trail.test/${i}`)
  const pending = urls.map((url, i) => api.linkPreview(3, url, i === 3 ? cancel.signal : undefined))
  const results = Promise.allSettled(pending)
  cancel.abort()
  await expect(pending[3]).rejects.toBe(cancel.signal.reason)
  await expect(api.linkPreview(3, urls[3]!, cancel.signal)).rejects.toBe(cancel.signal.reason)
  expect(started).toEqual(urls.slice(0, 3))
  first.resolve(undefined)
  await expect(pending[4]).resolves.toMatchObject({ link: urls[4] })
  others.resolve(undefined)
  expect((await results).map(result => result.status)).toEqual(["rejected", "fulfilled", "fulfilled", "rejected", "fulfilled"])
  expect(started).toEqual([...urls.slice(0, 3), urls[4]])
})
