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

it("shows built-in hosting it cannot read and never promises the only other destination", () => {
  const saved = {
    version: { id: "p", configuration: "one", credential: "two" },
    service: "zipline", name: "Photos", credential: "saved" as const, allowed: true,
    uploadBase: "https://up.test/", readBase: "https://public.test/",
  }
  const list = { services: ["zipline"], destinations: [saved], default: "" }
  expect(destinationPanel(list, { status: "disabled", limit: 0 })?.hint).toContain("use the only available destination")
  const panel = destinationPanel(list, { status: "unknown", limit: 0 })
  expect(panel?.rows[0]).toEqual({ name: "Built-in hosting", editable: false, selected: false, status: "Update or reload blabbrr to use this" })
  expect(panel?.hint).toContain("asks each time")
  const newer = destinationPanel({ ...list, services: ["zipline", "tape"], destinations: [{ ...saved, service: "tape" }] })
  expect(newer?.rows[0]).toMatchObject({ editable: false, target: undefined, status: "tape · Update or reload blabbrr to use this" })
})

it("replaces S3 credentials together and requires separate setup after a move", () => {
  const panel = destinationPanel({ services: ["s3"], destinations: [] })
  const initial = panel!.forms[0]!.initial
  const draft = { ...initial, name: "Photos", uploadBase: "https://put.test/", readBase: "https://read.test/", bucket: "photos", region: "auto", accessKeyId: "id", apiKey: "secret", sessionToken: "token" }
  expect(destinationChange(draft)).toMatchObject({ addressing: "path", bucket: "photos", region: "auto", accessKeyId: "id", apiKey: "secret", sessionToken: "token" })
  const saved = { service: "s3", version: { id: "p", configuration: "a", credential: "b" }, name: draft.name, uploadBase: draft.uploadBase, readBase: draft.readBase, bucket: draft.bucket, region: draft.region, addressing: "path", allowed: true, credential: "saved" as const }
  const edit = destinationPanel({ services: ["s3"], destinations: [saved] })!.rows[0]!.draft!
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

it("says that blabbrr asks each time when it cannot read one of the destinations", () => {
  const local = { status: "enabled" as const, readBase: "chat", limit: 1024, configuration: "rev" }
  const saved = { service: "chibisafe", version: { id: "p", configuration: "a", credential: "b" }, name: "Photos", uploadBase: "https://put.test/", readBase: "https://read.test/", allowed: true }
  const hint = (credential: "none" | "unreadable") => destinationPanel({ services: ["chibisafe"], destinations: [{ ...saved, credential }], default: "" }, local)?.hint
  expect(hint("none")).toContain("use the only available destination")
  expect(hint("unreadable")).toContain("blabbrr asks each time")
})

it("explains that uploads are off when it cannot read the destinations", () => {
  const local = { status: "enabled" as const, readBase: "chat", limit: 1024, configuration: "rev" }
  expect(destinationPanel(null, local)).toMatchObject({
    title: "Destinations", forms: [], rows: [], add: null,
    hint: "Uploads are off. Update or reload blabbrr to read your destinations.",
  })
})
