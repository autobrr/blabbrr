import type { Preferences } from "@/protocol"
import type { GifPress } from "@/core/timeline"

type GifState = "playing" | "still" | "paused"

type Input = {
  readonly choice: Preferences["gifPlayback"]
  readonly reducedMotion: boolean
  readonly inView: boolean
  readonly shown: boolean
  readonly hovered: boolean
  readonly press: GifPress | undefined
}

export function gifState({ choice, reducedMotion, inView, shown, hovered, press }: Input): GifState {
  if (!inView || !shown) return "paused"
  if (press === "pause") return "still"
  if (press === "play") return "playing"
  return (choice === "automatic" && !reducedMotion) || hovered ? "playing" : "still"
}

export function gifButton(state: GifState) {
  switch (state) {
    case "playing":
      return { label: "Pause GIF", press: "pause" } as const
    case "still":
      return { label: "Play GIF", press: "play" } as const
    case "paused":
      return null
  }
}
