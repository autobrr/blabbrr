import { describe, expect, it } from "vitest"
import { z } from "zod"

import * as protocol from "./index"
import * as providers from "./providers"

type Path = readonly (string | number)[]
type Effect = { readonly kind: "refuses" } | { readonly kind: "changes" | "leaves out"; readonly at: Path }
type Fixed = { readonly at: Path; readonly value: unknown; readonly key: boolean; readonly effect: Effect }
type Def = {
  readonly type: string
  readonly shape: Record<string, z.ZodType>
  readonly options: readonly [z.ZodType, ...z.ZodType[]]
  readonly innerType: z.ZodType
  readonly element: z.ZodType
  readonly keyType: z.ZodType
  readonly valueType: z.ZodType
  readonly in: z.ZodType
  readonly entries: Record<string, string>
  readonly values: readonly unknown[]
}

const strictAnswers = ["autobrrRevocation", "buffer", "cleanupPreview", "cleanupStatus", "linkPreview", "openRequest", "storageReport", "uploadGrant"]

const text = ["blue", "7", "#aabbcc", "a".repeat(64), "A".repeat(32), "https://files.example/", "inline; filename"]
const wrappers = ["optional", "nullable", "default", "catch", "readonly"]
const def = (schema: z.ZodType) => schema.def as unknown as Def
const answers = Object.entries<unknown>(protocol).filter((entry): entry is [string, z.ZodType] => entry[1] instanceof z.ZodType && !(entry[0] in providers))
const leavesOut = (schema: z.ZodType) => def(schema).type === "union" && def(schema).options.some(option => def(option).type === "pipe")

let numbers = 0

function samples(schema: z.ZodType): unknown[] {
  const inner = def(schema)
  if (wrappers.includes(inner.type)) return samples(inner.innerType)
  if (leavesOut(schema)) return samples(inner.options[0])
  switch (inner.type) {
    case "pipe": return samples(inner.in)
    case "string": {
      const accepted = text.find(sample => schema.safeParse(sample).success)
      if (accepted === undefined) throw new Error("Add a sample text that this field accepts.")
      return [accepted]
    }
    case "number": return [++numbers]
    case "boolean": return [true]
    case "enum": return [Object.values(inner.entries)[0]]
    case "literal": return [inner.values[0]]
    case "array": return [[...samples(inner.element), ...samples(inner.element)]]
    case "union": return inner.options.flatMap(samples)
    case "record": return [Object.fromEntries(samples(inner.keyType).map(key => [String(key), samples(inner.valueType)[0]]))]
    case "object": {
      const fields = Object.entries(inner.shape).map(([name, field]) => [name, samples(field)] as const)
      const first = Object.fromEntries(fields.map(([name, [value]]) => [name, value]))
      return [first, ...fields.flatMap(([name, [, ...others]]) => others.map(value => ({ ...first, [name]: value })))]
    }
    default: throw new Error(`Teach this test to sample ${inner.type}.`)
  }
}

function fixedValues(schema: z.ZodType, value: unknown, at: Path = [], effect: Effect = { kind: "refuses" }): Fixed[] {
  const inner = def(schema)
  if (wrappers.includes(inner.type)) return fixedValues(inner.innerType, value, at, inner.type === "catch" ? { kind: "changes", at } : effect)
  if (leavesOut(schema)) {
    return fixedValues(inner.options[0], value, at, effect).map(fixed => fixed.at.length === at.length + 1 && fixed.at.at(-1) === "kind" ? { ...fixed, effect: { kind: "leaves out", at } } : fixed)
  }
  switch (inner.type) {
    case "pipe": return fixedValues(inner.in, value, at, effect)
    case "enum": case "literal": return [{ at, value, key: false, effect }]
    case "array": return (value as unknown[]).flatMap((entry, index) => fixedValues(inner.element, entry, [...at, index], effect))
    case "union": return inner.options.filter(option => option.safeParse(value).success).flatMap(option => fixedValues(option, value, at, effect))
    case "object": return Object.entries(inner.shape).flatMap(([name, field]) => fixedValues(field, (value as Record<string, unknown>)[name], [...at, name], effect))
    case "record": return Object.entries(value as object).flatMap(([name, entry]) => [
      ...fixedValues(inner.keyType, name, [...at, name], effect).map(fixed => ({ ...fixed, key: true })),
      ...fixedValues(inner.valueType, entry, [...at, name], effect),
    ])
    default: return []
  }
}

function withNewFields(schema: z.ZodType, value: unknown): unknown {
  const inner = def(schema)
  if (wrappers.includes(inner.type)) return withNewFields(inner.innerType, value)
  switch (inner.type) {
    case "pipe": return withNewFields(inner.in, value)
    case "union": return withNewFields(inner.options.find(option => option.safeParse(value).success) ?? inner.options[0], value)
    case "array": return (value as unknown[]).map(entry => withNewFields(inner.element, entry))
    case "record": return Object.fromEntries(Object.entries(value as object).map(([name, entry]) => [name, withNewFields(inner.valueType, entry)]))
    case "object": return { ...Object.fromEntries(Object.entries(inner.shape).map(([name, field]) => [name, withNewFields(field, (value as Record<string, unknown>)[name])])), newer: { field: [1] } }
    default: return value
  }
}

function edited(target: unknown, [step, ...rest]: Path, edit: (parent: Record<string, unknown>, name: string) => void): unknown {
  const copy = (Array.isArray(target) ? [...target as unknown[]] : { ...target as object }) as Record<string, unknown>
  const name = String(step)
  if (rest.length) copy[name] = edited(copy[name], rest, edit)
  else edit(copy, name)
  return copy
}

function withNewValue(sample: unknown, { at, value, key }: Fixed): unknown {
  const newer = typeof value === "number" ? 987_654 : "newer"
  return edited(sample, at, (parent, name) => {
    if (key) {
      parent[newer] = parent[name]
      Reflect.deleteProperty(parent, name)
    } else parent[name] = newer
  })
}

const without = (answer: unknown, at: Path) => at.length ? edited(answer, at, (parent, name) => {
  if (Array.isArray(parent)) parent.splice(Number(name), 1)
  else Reflect.deleteProperty(parent, name)
}) : null

describe("an answer from a newer server", () => {
  it.each(answers)("keeps %s the same with a new field at every level", (_, schema) => {
    for (const sample of samples(schema)) expect(schema.parse(withNewFields(schema, sample))).toEqual(schema.parse(sample))
  })

  it.each(answers)("changes only the item with a new value in %s, or refuses a strict answer", (_, schema) => {
    for (const sample of samples(schema)) {
      const usual: unknown = schema.parse(sample)
      for (const fixed of fixedValues(schema, sample)) {
        const place = fixed.at.join(".")
        const read = schema.safeParse(withNewValue(sample, fixed), { reportInput: true })
        expect(read.success, place).toBe(fixed.effect.kind !== "refuses")
        if (fixed.effect.kind === "refuses") expect(protocol.needsUpdate(read.error), place).toBe(true)
        else if (fixed.effect.kind === "leaves out") expect(read.data, place).toEqual(without(usual, fixed.effect.at))
        else expect(without(read.data, fixed.effect.at), place).toEqual(without(usual, fixed.effect.at))
      }
    }
  })

  it("is refused only where a guess could delete, upload or expose something", () => {
    const refusing = answers.filter(([, schema]) => samples(schema).some(sample => fixedValues(schema, sample).some(({ effect }) => effect.kind === "refuses")))
    expect(refusing.map(([name]) => name).sort()).toEqual(strictAnswers)
  })
})
