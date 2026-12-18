import { expect, it } from "vitest"

import { destinationChange, destinationPanel } from "./destinations"

it("offers only enabled upload services and resolves Zipline's optional public address to the upload origin", () => {
  const panel = destinationPanel({ services: ["other", "zipline"], destinations: [] })
  expect(panel?.forms.map(form => form.id)).toEqual(["zipline"])
  const readField = panel?.forms[0]?.fields.find(field => field.id === "readBase")
  expect(readField?.hint).toBe("If Zipline returns links on a different address from the upload URL, enter it here. Leave blank to use the upload origin. Set any custom domain in Zipline too.")
  const draft = { ...panel!.forms[0]!.initial, name: "Team", uploadBase: "https://put.test/zip", apiKey: "marker" }
  expect(destinationChange(draft)).toMatchObject({ service: "zipline", readBase: "https://put.test/", uploadBase: "https://put.test/zip/" })
  expect(destinationChange({ ...draft, readBase: "https://get.test/files" }).readBase).toBe("https://get.test/files/")
  expect(() => destinationChange({ ...draft, service: "chibisafe" })).toThrow("HTTPS")
  expect(() => destinationChange({ ...draft, readBase: "http://get.test/" })).toThrow("HTTPS")
  expect(() => destinationChange({ ...draft, apiKey: "" })).toThrow("token")
  expect(destinationPanel({ services: ["other"], destinations: [] })).toBeNull()
})

it("offers only ready defaults and keeps excluded destinations for removal", () => {
  const local = { status: "enabled" as const, readBase: "chat", limit: 1024, configuration: "rev" }
  const saved = {
    version: { id: "p", configuration: "one", credential: "two" },
    service: "zipline", name: "Photos", credential: "saved" as const, allowed: true,
    uploadBase: "https://up.test/", readBase: "https://public.test/",
  }
  const list = { services: ["zipline"], destinations: [saved] }
  expect(destinationPanel(list, local)?.rows[0]?.target).toBeUndefined()
  const ready = destinationPanel({ ...list, default: "" }, local)
  expect(ready?.hint).toContain("asks each time")
  expect(ready?.rows.map(row => row.target?.id)).toEqual(["built-in", "p"])
  const missing = destinationPanel({ ...list, default: "p", services: [] }, local)
  expect(missing?.hint).toContain("unavailable")
  expect(missing?.rows[1]).toMatchObject({ selected: true, editable: false, target: undefined, status: "Zipline · Disabled by server" })
  const full = destinationPanel({ ...list, default: "built-in" }, { status: "full", limit: 0 })
  expect(full?.rows[0]?.status).toBe("Storage full")
  expect(full?.hint).toContain("unavailable")
})
