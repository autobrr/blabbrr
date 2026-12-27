import { choicesIn, isFollowing, type AppearanceAnswer, type AppearanceChoices, type AppearanceSharing, type AppearanceState } from "../appearance"
import type { Choice } from "./appearance"
import type { Catalog } from "./catalog"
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

const sharePanels = {
  ready: { hint: shareHint, action: shareLabel, busy: false, status: null, problem: null },
  pending: { hint: shareHint, action: "Sharing…", busy: true, status: null, problem: null },
  failed: { hint: shareHint, action: shareLabel, busy: false, status: null, problem: "Couldn’t share your appearance. Check the connection and try again." },
  saved: { hint: sharedHint, action: null, busy: false, status: "Appearance shared.", problem: null },
  conflict: { hint: sharedHint, action: null, busy: false, status: "Another device shared its appearance first. You’ve kept your own choices here.", problem: null },
  shared: { hint: sharedHint, action: null, busy: false, status: null, problem: null },
} as const satisfies Record<AppearanceSharing, unknown>

export function appearanceShare(sharing: AppearanceSharing | null) {
  return sharing && { title: "Shared appearance", state: sharing, ...sharePanels[sharing] }
}
