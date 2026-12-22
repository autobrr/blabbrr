import { z } from "zod"

type Value = string | number

export function known<const Known extends Value, const Fallback extends Value | undefined>(values: readonly Known[], fallback: Fallback) {
  const list: z.ZodType<Known | Fallback> = z.literal(values)
  return list.catch(fallback)
}

export function strict<Schema extends z.ZodType>(schema: Schema): Schema {
  return schema
}

export function recognized<Shape extends { readonly kind: z.ZodType }>(item: z.ZodObject<Shape>) {
  const newer = z.string().refine(kind => !item.shape.kind.safeParse(kind).success, { abort: true })
  return z.union([item, z.object({ kind: newer }).transform(() => null)])
}

function unknownValue(issue: z.core.$ZodIssue): boolean {
  if (issue.code === "invalid_value") return issue.input !== undefined
  if (issue.code === "invalid_union") return issue.errors.every(option => option.some(unknownValue))
  return issue.code === "unrecognized_keys"
}

export function needsUpdate(error: unknown): boolean {
  return error instanceof z.ZodError && error.issues.some(unknownValue)
}
