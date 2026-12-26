import { expect, it } from "vitest"

import { createApi } from "./http"

const zone = "America/Los_Angeles"

function rig() {
  const asked: (string | null)[] = []
  const api = createApi({
    exchange: (_, path) => {
      asked.push(new URL(path, "https://chat.test").searchParams.get("zone"))
      return Promise.resolve({ status: 200, payload: { query: { terms: [] }, hits: [], empty: true } })
    },
  })
  const search = (named?: string) => api.search("after:2026-07-04", null, null, undefined, named)
  return { api, asked, search }
}

it("sends the time zone with a search so that dates mean the reader’s own days", async () => {
  const { asked, search } = rig()
  for (const named of [zone, "", undefined]) await search(named)
  expect(asked).toEqual([zone, null, null])
})

it("searches without the time zone until the server lists the feature", async () => {
  const { api, asked, search } = rig()
  api.support([])
  await search(zone)
  api.support(["search-zone"])
  await search(zone)
  api.awaitSupport()
  await search(zone)
  expect(asked).toEqual([null, zone, null])
})
