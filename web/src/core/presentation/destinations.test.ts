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
