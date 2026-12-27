export type AppearanceChoices = {
  readonly theme?: string
  readonly mode?: string
  readonly variations?: Readonly<Record<string, string>>
  readonly font?: string
  readonly size?: string
}

const plainSettings = ["theme", "mode", "font", "size"] as const

export type AppearanceSetting = (typeof plainSettings)[number] | { readonly accent: string }

export function fieldsOf(value: unknown): Readonly<Record<string, unknown>> {
  return typeof value === "object" && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : {}
}

export function choicesIn(value: unknown): AppearanceChoices {
  const fields = fieldsOf(value)
  const texts = plainSettings.flatMap((name) => {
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

export function choiceFor(choices: AppearanceChoices, setting: AppearanceSetting): string | undefined {
  return typeof setting === "string" ? choices[setting] : choices.variations?.[setting.accent]
}

export function choiceOf(setting: AppearanceSetting, value: string): AppearanceChoices {
  return typeof setting === "string" ? { [setting]: value } : { variations: { [setting.accent]: value } }
}

export function filteredChoices(choices: AppearanceChoices, keeps: (setting: AppearanceSetting, value: string) => boolean): AppearanceChoices {
  const texts = plainSettings.flatMap((name) => {
    const value = choices[name]
    return value !== undefined && keeps(name, value) ? [[name, value] as const] : []
  })
  const variations = Object.entries(choices.variations ?? {}).filter(([accent, value]) => keeps({ accent }, value))
  return choicesIn({ ...Object.fromEntries(texts), variations: Object.fromEntries(variations) })
}

export function remainingChoices(choices: AppearanceChoices, published: AppearanceChoices): AppearanceChoices {
  return filteredChoices(choices, (setting, value) => choiceFor(published, setting) !== value)
}

export function sameChoices(left: AppearanceChoices, right: AppearanceChoices): boolean {
  return isFollowing(remainingChoices(left, right)) && isFollowing(remainingChoices(right, left))
}
