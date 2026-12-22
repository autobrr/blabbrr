import { Linter } from "eslint"
import { expect, it } from "vitest"

import { fixedValues } from "./fixed-values.mjs"

function lint(code) {
  return new Linter().verify(code, [{ rules: { "no-restricted-syntax": ["error", fixedValues] } }]).map(({ message }) => message)
}

it("asks for a fallback or a strict mark on every fixed list in a server answer", () => {
  for (const list of [`z.enum(["a", "b"])`, `z.literal("a")`, `z.union([a, b])`, `z.discriminatedUnion("kind", [a, b])`, `z["enum"](["a"])`, `z.object({ a: z.enum(["a"]).optional() })`, `z.enum(["a"]).catch("a")`]) {
    expect(lint(`const answer = ${list}`), list).toEqual([fixedValues.message])
  }
  expect(fixedValues.message).toMatch(/known\(values, fallback\).*strict\(schema\)/)
})

it("accepts a list that has a fallback or is marked strict, with everything inside it", () => {
  for (const list of [`known(["a", "b"], "a").optional()`, `strict(z.enum(["a", "b"]))`, `strict(z.union([z.object({ kind: z.literal("a") }), b]))`, `z.object({ a: strict(z.enum(["a"])).optional() })`]) {
    expect(lint(`const answer = ${list}`), list).toEqual([])
  }
})

it("does not let a strict list excuse the one beside it", () => {
  expect(lint(`const answer = z.object({ a: strict(z.enum(["a"])), b: z.enum(["b"]) })`)).toEqual([fixedValues.message])
})
