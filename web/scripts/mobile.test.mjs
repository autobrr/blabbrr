import { execFileSync } from "node:child_process"
import { mkdtempSync, readFileSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { afterAll, describe, expect, it } from "vitest"

import { bundleRune } from "./rune-bundle.mjs"

describe("the Swift files for the phone clients", () => {
  const directory = mkdtempSync(join(tmpdir(), "blabbrr-mobile-"))
  afterAll(() => rmSync(directory, { recursive: true }))
  execFileSync("node", ["scripts/mobile.mjs", "swift", directory])
  const labels = readFileSync(join(directory, "Labels.swift"), "utf8")
  const questions = readFileSync(join(directory, "Questions.swift"), "utf8")

  it("never mention trackers", () => {
    expect(labels).not.toMatch(/tracker/i)
    expect(questions).not.toMatch(/tracker/i)
  })

  it("ask everything else and label the screen that adds a network", () => {
    expect(questions).toContain("case initialSetup(preset: JSON)")
    expect(questions).toContain("case messageLink(query: String)")
    const group = labels.split("enum AddNetwork {")[1]?.split("}")[0] ?? ""
    expect(Array.from(group.matchAll(/static let (\w+) = ".+"/g), ([, name]) => name).sort())
      .toEqual(["browser", "detail", "error", "loading", "retry", "soju"])
    expect(group).toContain('"You can also add networks in the browser."')
  })
})

it("builds the tracker list into the desktop client and leaves it out of the phone clients", async () => {
  const code = async (entry) => (await bundleRune(entry)).output[0].code
  expect(await code("src/native/desktopClient.ts")).toMatch(/tracker/i)
  expect(await code("src/native/phoneClient.ts")).not.toMatch(/tracker/i)
}, 60_000)
