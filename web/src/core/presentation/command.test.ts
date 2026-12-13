import { describe, expect, it } from "vitest"

import { isCommand } from "./command"

describe("isCommand", () => {
  it("runs slash commands and sends lines and actions as chat", () => {
    expect(isCommand("/join #help")).toBe(true)
    expect(isCommand("  /msg NickServ help")).toBe(true)
    expect(isCommand("/part")).toBe(true)
    expect(isCommand("/me waves")).toBe(false)
    expect(isCommand("/ME waves")).toBe(false)
    expect(isCommand("/me")).toBe(false)
    expect(isCommand("/mega is a word")).toBe(true)
    expect(isCommand("//join is how you type it")).toBe(false)
    expect(isCommand("hello /join")).toBe(false)
  })
})
