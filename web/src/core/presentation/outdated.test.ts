import { describe, expect, it } from "vitest"

import { outdatedPanel } from "."

const older = { side: "server", client: "1.5.0", server: "1.0.0", needs: "1.2.0", signedIn: true, checking: false, unanswered: false } as const

describe("the panel for versions that are too far apart", () => {
  it("names the version of the server and the one this client needs", () => {
    expect(outdatedPanel(older)).toEqual({
      side: "server",
      message: "This server runs 1.0.0. This version of blabbrr needs 1.2.0 or newer. The server needs an update before you can use it here.",
      versions: [{ label: "This app", version: "1.5.0" }, { label: "Server", version: "1.0.0" }],
      retry: "Try again", checking: false, signOut: "Sign out", problem: null,
    })
  })

  it("says which server this client needs when the server reports no version", () => {
    expect(outdatedPanel({ ...older, server: null })).toMatchObject({
      message: "This server is too old for this version of blabbrr. The server needs an update before you can use it here.",
      versions: [{ label: "This app", version: "1.5.0" }, { label: "Needed server", version: "1.2.0 or newer" }],
    })
  })

  it("asks for an update of the client and names the version it needs", () => {
    const needed = [{ label: "This app", version: "1.5.0" }, { label: "Needed", version: "1.6.0 or newer" }]
    const newer = { ...older, side: "client", server: "2.0.0", needs: "1.6.0+1234567" } as const
    expect(outdatedPanel(newer)).toMatchObject({
      side: "client",
      message: "This version of blabbrr is too old for this server. Update blabbrr to keep using it here.",
      versions: [...needed, { label: "Server", version: "2.0.0" }],
    })
    expect(outdatedPanel({ ...newer, server: null, signedIn: false }).versions).toEqual(needed)
  })

  it("names the commit of a nightly server below the sentence", () => {
    const { message, versions } = outdatedPanel({ ...older, server: "0.3.1-nightly.20261218153000+8d548ba", needs: "0.4.0+1234567" })
    expect(message).toContain("This server runs 0.3.1-nightly.20261218153000. This version of blabbrr needs 0.4.0 or newer.")
    expect(versions).toEqual([{ label: "This app", version: "1.5.0" }, { label: "Server", version: "0.3.1-nightly.20261218153000+8d548ba" }])
  })

  it("offers Sign out only to someone who is signed in", () => {
    expect(outdatedPanel({ ...older, signedIn: false }).signOut).toBeNull()
  })

  it("shows a check that runs and one the server did not answer", () => {
    expect(outdatedPanel({ ...older, checking: true })).toMatchObject({ retry: "Checking", checking: true, problem: null })
    expect(outdatedPanel({ ...older, unanswered: true })).toMatchObject({ retry: "Try again", problem: "The server did not answer." })
  })
})
