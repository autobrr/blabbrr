import { expect, it } from "vitest"

import { createApi } from "./http"

it("sends the time zone with a search so that dates mean the reader’s own days", async () => {
  const asked: (string | null)[] = []
  const exchange = (_: string, path: string) => {
    asked.push(new URL(path, "https://chat.test").searchParams.get("zone"))
    return Promise.resolve({ status: 200, payload: { query: { terms: [] }, hits: [], empty: true } })
  }
  for (const zone of [() => "America/Los_Angeles", () => "", undefined]) {
    await createApi({ exchange, zone }).search("after:2026-07-04", null, null)
  }
  expect(asked).toEqual(["America/Los_Angeles", null, null])
})
