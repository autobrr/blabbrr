import { expect, it } from "vitest"

import type { MemberList, Role } from "@/protocol"

import { people } from "./members"

const channel = (mine: Role | undefined): MemberList => ({
  members: [
    { nick: "Ash", role: "op" }, { nick: "Birch", role: "op" }, { nick: "Cedar", role: "voice" },
    { nick: "[Me]", role: mine }, { nick: "Fern" }, { nick: "Maple" },
  ],
  may: ["kick", "op", "voice", "devoice"], byAccount: { ban: undefined, quiet: undefined },
})

it.each([
  ["op", ["Ash", "Birch", "Cedar", "Fern", "Maple"]],
  ["halfop", ["Cedar", "Fern", "Maple"]],
] as const)("offers the %s moderation of everyone but themselves", (mine, others) => {
  const members = people(channel(mine), "{me}", "", "#trees").rows.flatMap((row) => "nick" in row ? [row] : [])
  expect(members.filter((row) => row.mine).map((row) => row.nick)).toEqual(["[Me]"])
  expect(members.filter((row) => row.moderates).map((row) => row.nick).sort()).toEqual(others)
})
