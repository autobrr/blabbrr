import { expect, it } from "vitest"

import { copySelection } from "./selection"

const relayOf = (message: number) => (message === 80 ? "bridge" : undefined)

it("names the relay of a copied line that shows only its mark", () => {
  const parts: [string, string][] = [["message-time-80", "09:00"], ["author-role-80", "@"], ["author-80", "pine"], ["body-80", "hello"], ["message-time-81", "09:01"], ["author-81", "oak"], ["body-81", "hi"]]
  expect(copySelection(parts, relayOf)).toBe("09:00\t@pine via bridge\thello\n09:01\toak\thi")
})

it("keeps the selected part of a relay that is written out", () => {
  expect(copySelection([["body-79", "end"], ["author-80", "pine"], ["via-80", "via br"]], relayOf)).toBe("end\npine via br")
})

it("leaves the relay out when the selection stops inside the name", () => {
  expect(copySelection([["body-79", "end"], ["author-80", "pi"]], relayOf)).toBe("end\npi")
})
