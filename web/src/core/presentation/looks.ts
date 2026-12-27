import { choiceFor, choicesIn, isFollowing, type AppearanceAnswer, type AppearanceChoices, type AppearanceScope, type AppearanceSetting, type AppearanceSharing, type AppearanceState } from "../appearance"
import { resolveTarget, type Choice } from "./appearance"
import type { Catalog } from "./catalog"
import { chatFontFor } from "./chatFont"
import { textSizes, type TextSize } from "./layout"

export type { AppearanceChoices } from "../appearance"

export function themeChoice(catalog: Catalog, { theme, mode, variations = {} }: AppearanceChoices): Choice {
  const known = Object.entries(variations).filter(([id, accent]) =>
    catalog.themes.some((entry) => entry.id === id && entry.variations.some((variation) => variation.id === accent)))
  return {
    theme: catalog.themes.find((entry) => entry.id === theme)?.id ?? catalog.themes[0].id,
    mode: mode === "light" || mode === "dark" ? mode : "system",
    variations: Object.fromEntries(known),
  }
}

export function textSizeFor(size: unknown): TextSize {
  return textSizes.find((known) => known === size) ?? "default"
}

export function shownAppearance(catalog: Catalog, choices: AppearanceChoices): AppearanceChoices {
  const choice = themeChoice(catalog, choices)
  const accents = catalog.themes.flatMap(({ id }) => {
    const { variation } = resolveTarget(catalog, choice, id, false)
    return variation === null ? [] : [[id, variation] as const]
  })
  return { theme: choice.theme, mode: choice.mode, font: chatFontFor(choices.font).id, size: textSizeFor(choices.size), variations: Object.fromEntries(accents) }
}

export function previousAppearance(catalog: Catalog, saved: unknown) {
  const { theme, mode, font, size, variations } = choicesIn(saved)
  const defaults = { theme: catalog.themes[0].id, mode: "system", font: "theme", size: "default" }
  const customized = Object.entries({ theme, mode, font, size }).filter(([name, value]) => value !== defaults[name as keyof typeof defaults])
  const choices = choicesIn({ ...Object.fromEntries(customized), variations })
  return isFollowing(choices) ? null : choices
}

type OfferAction = { readonly answer: AppearanceAnswer; readonly label: string }

const keep: OfferAction = { answer: "keep", label: "Keep" }
const later: OfferAction = { answer: "later", label: "Not now" }
const decline: OfferAction = { answer: "decline", label: "Don’t keep" }
const hint = "Use the saved colors, font and text size for this account."

export function appearanceOffer(offer: AppearanceState["offer"]) {
  return offer && {
    gate: offer.gate,
    title: "Keep previous appearance on\u00a0this\u00a0device?",
    hint: offer.gate ? hint + " You can decide later in Settings." : hint,
    actions: offer.gate ? [keep, later, decline] : [keep, decline],
  }
}

const shareLabel = "Share this device’s appearance"
const shareHint = "Use these colors, chat font and text size on your other devices. Each keeps the settings you’ve changed there."
const sharedHint = "Your devices share the same defaults. Changes you make here stay on this device."
const followedHint = "Changing a shared setting updates it on every device that uses it. To keep a change here, choose “This device only” first."

const sharePanels = {
  ready: { hint: shareHint, action: shareLabel, busy: false, status: null, problem: null },
  pending: { hint: shareHint, action: "Sharing…", busy: true, status: null, problem: null },
  failed: { hint: shareHint, action: shareLabel, busy: false, status: null, problem: "Couldn’t share your appearance. Check the connection and try again." },
  saved: { hint: null, action: null, busy: false, status: "Appearance shared.", problem: null },
  conflict: { hint: null, action: null, busy: false, status: "Another device shared its appearance first. You’ve kept your own choices here.", problem: null },
  shared: { hint: null, action: null, busy: false, status: null, problem: null },
  saving: { hint: null, action: null, busy: true, status: "Saving shared settings…", problem: null },
  unsaved: { hint: null, action: null, busy: false, status: null, problem: "Couldn’t save this change for your other devices. Check your connection and try again." },
} as const satisfies Record<AppearanceSharing, unknown>

type Shared = {
  readonly appearance: Pick<AppearanceState, "choices" | "own" | "sharing">
  readonly support: Readonly<Record<"shared-appearance-edits", boolean>>
}

export function appearanceShare({ appearance: { sharing }, support }: Shared) {
  if (!sharing) return null
  const { hint, ...panel } = sharePanels[sharing]
  return { title: "Shared appearance", state: sharing, ...panel, hint: hint ?? (support["shared-appearance-edits"] ? followedHint : sharedHint) }
}

const scopeChoices = [
  { id: "device", label: "This device only" },
  { id: "shared", label: "Use shared default" },
] as const satisfies ReadonlyArray<{ readonly id: AppearanceScope; readonly label: string }>

export function appearanceScopes(catalog: Catalog, { appearance: { choices, own, sharing }, support }: Shared, shown?: string) {
  if (!support["shared-appearance-edits"] || !sharing || sharing === "ready" || sharing === "pending" || sharing === "failed") return null
  const scope = (setting: AppearanceSetting, label: string) =>
    ({ setting, label, scope: choiceFor(own, setting) === undefined ? "shared" as const : "device" as const, choices: scopeChoices })
  const { theme } = resolveTarget(catalog, themeChoice(catalog, choices), shown ?? null, false)
  return {
    theme: scope("theme", "Where your theme applies"),
    mode: scope("mode", "Where your color mode applies"),
    accent: theme.variations.length > 0 ? scope({ accent: theme.id }, `Where your accent for ${theme.name} applies`) : null,
    size: scope("size", "Where your text size applies"),
    font: scope("font", "Where your chat font applies"),
  }
}

export type SettingScope = NonNullable<ReturnType<typeof appearanceScopes>>["theme"]

export function quickScope(catalog: Catalog, state: Shared, shown: string): string | null {
  const scopes = appearanceScopes(catalog, state, shown)
  if (!scopes) return null
  const { theme, mode, accent } = scopes
  const quick = [["theme", theme], ["color mode", mode], ["accent", accent]] as const
  const offered = quick.flatMap(([name, setting]) => setting ? [{ name, scope: setting.scope }] : [])
  const shared = offered.filter(({ scope }) => scope === "shared").map(({ name }) => name)
  if (shared.length === 0) return "Changes here stay on this device."
  if (shared.length === offered.length) return "Changes here update your shared defaults."
  return `Only changes to your ${shared.join(" and ")} apply across devices.`
}
