import { readFileSync } from "node:fs"
import path from "node:path"

import { describe, expect, it } from "vitest"

import { featureNeeds } from "../../src/core/transport/features.ts"
import { compareBaseline, inventory, readBaseline } from "./baseline.mjs"

const compat = JSON.parse(readFileSync(path.resolve(import.meta.dirname, "../../../internal/compat/compat.json"), "utf8"))

describe("the baseline of requests", () => {
  it("covers every request of the client that names no feature", () => {
    const { unnamed, unused, unknown } = compareBaseline(inventory(), readBaseline(), featureNeeds)
    expect(unnamed, "Give each of these a server feature in src/core/transport/features.ts and internal/compat/compat.json").toEqual([])
    expect(unused, "Run node scripts/lint/baseline.mjs --write to drop what the client no longer sends").toEqual([])
    expect(unknown, "These features match no request of the client").toEqual([])
  }, 60_000)

  it("only names features that the server lists", () => {
    expect(Object.keys(featureNeeds).filter((feature) => !compat.features.includes(feature))).toEqual([])
  })

  it("lists methods, nested fields and choices, and leaves out what is not sent", () => {
    const entry = path.join(import.meta.dirname, "fixture.ts")
    const api = `export type Api = {
      readonly secure: () => boolean
      readonly send: (room: number, body: { text: string; quote?: "auto" | "never"; rows: readonly { id?: string }[]; values: Record<string, boolean>; follow?: true }, signal?: AbortSignal, abort?: () => void) => Promise<void>
      readonly upload: (file: string, onCancel: () => void, hosting: null, external?: { destination: { name: string; version: { id: string } }; current: () => boolean }) => Promise<void>
    }`
    expect(inventory(entry, { [entry]: api })).toEqual([
      "send", "send.0", "send.1", "send.1.follow", "send.1.follow=true", "send.1.quote", "send.1.quote=auto", "send.1.quote=never",
      "send.1.rows", "send.1.rows.*", "send.1.rows.*.id", "send.1.text", "send.1.values", "send.1.values.*",
      "send.1.values.*=false", "send.1.values.*=true",
      "upload", "upload.0", "upload.3", "upload.3.destination", "upload.3.destination.version", "upload.3.destination.version.id",
    ])
  }, 60_000)

  it("reports a new method, field or choice until a feature names it", () => {
    const baseline = ["send", "send.1", "send.1.quote", "send.1.quote=auto"]
    const uses = [...baseline, "pin", "pin.0", "send.1.quote=full", "send.1.silent"]
    expect(compareBaseline(uses, baseline, {}).unnamed).toEqual(["pin", "pin.0", "send.1.quote=full", "send.1.silent"])
    const needs = { pins: ["pin"], fullQuotes: ["send.1.quote=full"], silentMessages: ["send.1.silent"] }
    expect(compareBaseline(uses, baseline, needs)).toEqual({ unnamed: [], unused: [], unknown: [] })
  })

  it("reports what the client no longer sends and a feature that matches nothing", () => {
    expect(compareBaseline(["send"], ["me", "send"], { pins: ["pin"] })).toEqual({ unnamed: [], unused: ["me"], unknown: ["pins: pin"] })
  })
})
