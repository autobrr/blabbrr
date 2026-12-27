export type AppearanceChoices = {
  readonly theme?: string
  readonly mode?: string
  readonly variations?: Readonly<Record<string, string>>
  readonly font?: string
  readonly size?: string
}

export function fieldsOf(value: unknown): Readonly<Record<string, unknown>> {
  return typeof value === "object" && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : {}
}

export function choicesIn(value: unknown): AppearanceChoices {
  const fields = fieldsOf(value)
  const texts = (["theme", "mode", "font", "size"] as const).flatMap((name) => {
    const text = fields[name]
    return typeof text === "string" ? [[name, text] as const] : []
  })
  const variations = Object.entries(fieldsOf(fields.variations)).filter((entry): entry is [string, string] => typeof entry[1] === "string")
  return { ...Object.fromEntries(texts), ...(variations.length ? { variations: Object.fromEntries(variations) } : {}) }
}

export function isFollowing(choices: AppearanceChoices): boolean {
  return Object.keys(choices).length === 0
}

export function mergedChoices(base: AppearanceChoices, change: AppearanceChoices): AppearanceChoices {
  return choicesIn({ ...base, ...change, variations: { ...base.variations, ...change.variations } })
}
