import { stored } from "../kit"
import { textKey } from "./textBoot"

export const textSizes = ["small", "default", "large", "larger"] as const

export type TextSize = (typeof textSizes)[number]

export const textLabels: Readonly<Record<TextSize, string>> = { small: "Small", default: "Default", large: "Large", larger: "Larger" }

export function isTextSize(value: unknown): value is TextSize {
  return typeof value === "string" && (textSizes as readonly string[]).includes(value)
}

export const textSize = stored<TextSize>(textKey, (value) => (isTextSize(value) ? value : "default"), "default")

export function showText(root: HTMLElement, size: TextSize): void {
  if (size === "default") {
    delete root.dataset.text
  } else {
    root.dataset.text = size
  }
}

export function chooseText(size: TextSize): void {
  textSize.write(size)
  showText(document.documentElement, size)
}
