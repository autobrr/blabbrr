import { expect, it } from "vitest"

import { defaultPreferences } from "@/protocol"

import { controlsFor } from "./controls"

it.each([
  [true, ["grouped", "each", "hidden", "margin"]],
  [false, ["grouped", "each", "hidden"]],
])("offers the margin only when the server supports it: %s", (margin, choices) => {
  const control = controlsFor(defaultPreferences, { margin }).find(({ key }) => key === "statusMessages")
  expect(control?.choices.map(({ id }) => id)).toEqual(choices)
})
