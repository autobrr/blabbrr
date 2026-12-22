import { describe, expect, it } from "vitest"

import { outdated, outdatedClient } from "."

const nightly = (day: number, commit = "8d548ba") => `0.3.1-nightly.202612${day}153000+${commit}`
const build = { version: "1.5.0", minimumServerVersion: "1.2.0" }
const server = { version: "1.4.0", minimumClientVersion: "1.0.0", features: [] }

const ascending = [
  "0.2.9", "0.3.0", "0.3.1-1", "0.3.1-9", "0.3.1-10", "0.3.1-alpha", "0.3.1-alpha.1", "0.3.1-alpha.beta",
  nightly(18), nightly(19), "0.3.1", "0.3.2", "0.10.0", "1.0.0", "10.0.0",
]

describe("comparing a native client with its server", () => {
  it.each(ascending.slice(1).map((newer, index) => [ascending[index] ?? "", newer]))("puts %s before %s on both sides", (older, newer) => {
    expect(outdated({ ...build, minimumServerVersion: newer }, { ...server, version: older })).toEqual({ side: "server", client: "1.5.0", server: older, needs: newer })
    expect(outdated({ ...build, minimumServerVersion: older }, { ...server, version: newer })).toBeNull()
    expect(outdated({ version: older, minimumServerVersion: "0.0.0" }, { ...server, minimumClientVersion: newer })).toEqual({ side: "client", client: older, server: "1.4.0", needs: newer })
    expect(outdated({ version: newer, minimumServerVersion: "0.0.0" }, { ...server, minimumClientVersion: older })).toBeNull()
  })

  it("accepts the same version whatever commit it was built from", () => {
    expect(outdated({ ...build, minimumServerVersion: nightly(18, "aaaaaaa") }, { ...server, version: nightly(18, "bbbbbbb") })).toBeNull()
    expect(outdated(build, { ...server, version: "1.2.0+8d548ba" })).toBeNull()
  })

  it("asks for a newer client first when both sides are too old", () => {
    expect(outdated(build, { ...server, version: "1.0.0", minimumClientVersion: "2.0.0" })).toMatchObject({ side: "client", needs: "2.0.0" })
  })

  it("counts a server without the version endpoint as older than any minimum", () => {
    expect(outdated(build, null)).toEqual({ side: "server", client: "1.5.0", server: null, needs: "1.2.0" })
    expect(outdated({ ...build, minimumServerVersion: "0.0.0" }, null)).toBeNull()
  })

  it("never blocks a dev build on either side", () => {
    expect(outdated({ ...build, version: "dev" }, { ...server, version: "0.0.1", minimumClientVersion: "9.0.0" })).toBeNull()
    expect(outdated({ ...build, version: "dev" }, null)).toBeNull()
    expect(outdated(build, { ...server, version: "dev", minimumClientVersion: "9.0.0" })).toBeNull()
    expect(outdatedClient({ ...build, version: "dev" }, "9.0.0")).toBeNull()
  })

  it.each(["", "1.0", "v1.0.0", "01.0.0", "1.0.0-", "1.2.0-01", "1.2.0-rc.01", "latest"])("never blocks on the unreadable version %j", (version) => {
    expect(outdated(build, { ...server, version })).toBeNull()
    expect(outdated({ ...build, version }, { ...server, minimumClientVersion: "9.0.0" })).toBeNull()
    expect(outdatedClient(build, version)).toBeNull()
  })

  it("compares the client alone before sign-in", () => {
    expect(outdatedClient(build, "1.6.0")).toEqual({ side: "client", client: "1.5.0", server: null, needs: "1.6.0" })
    expect(outdatedClient(build, "1.5.0")).toBeNull()
    expect(outdatedClient(build, undefined)).toBeNull()
  })
})
