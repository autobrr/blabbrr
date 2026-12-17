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

it("replaces S3 credentials together and requires separate setup after a move", () => {
  const panel = destinationPanel({ services: ["s3"], destinations: [] })
  const initial = panel!.forms[0]!.initial
  const draft = { ...initial, name: "Photos", uploadBase: "https://put.test/", readBase: "https://read.test/", bucket: "photos", region: "auto", accessKeyId: "id", apiKey: "secret", sessionToken: "token" }
  expect(destinationChange(draft)).toMatchObject({ addressing: "path", bucket: "photos", region: "auto", accessKeyId: "id", apiKey: "secret", sessionToken: "token" })
  const saved = { service: "s3", version: { id: "p", configuration: "a", credential: "b" }, name: draft.name, uploadBase: draft.uploadBase, readBase: draft.readBase, bucket: draft.bucket, region: draft.region, addressing: "path", allowed: true, credential: "saved" as const }
  const edit = destinationPanel({ services: ["s3"], destinations: [saved] })!.rows[0]!.draft
  expect(destinationChange(edit).apiKey).toBeUndefined()
  expect(destinationChange({ ...edit, clear: true }).apiKey).toBe("")
  expect(() => destinationChange({ ...edit, sessionToken: "new" })).toThrow()
  for (const change of [{ bucket: "other" }, { region: "us-east-1" }, { addressing: "virtual" }]) {
    expect(() => destinationChange({ ...draft, saved, ...change })).toThrow(/Save/)
    expect(destinationChange({ ...edit, ...change }).apiKey).toBeUndefined()
  }
})

it("offers a Gofile name with fixed addresses and no key, then an explicit reset", () => {
  const panel = destinationPanel({ services: ["gofile"], destinations: [] })!
  const form = panel.forms[0]!
  expect(form.fields.map(field => field.id)).toEqual(["name"])
  const draft = { ...form.initial, name: "Quick share" }
  const change = destinationChange(draft)
  expect(change).toEqual({ name: "Quick share", service: "gofile", uploadBase: "https://upload.gofile.io/", readBase: "https://gofile.io/d/" })
  const saved = { ...change, name: draft.name, version: { id: "guest", configuration: "fixed", credential: "one" }, credential: "saved" as const, allowed: true }
  expect(destinationChange({ ...draft, saved, clear: true })).toMatchObject({ version: saved.version, apiKey: "" })
})
