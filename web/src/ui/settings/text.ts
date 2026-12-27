import { textSizeFor } from "@/core/presentation"
import { useSessionState } from "../kit"

export function useTextSize() {
  return useSessionState((state) => textSizeFor(state.appearance.choices.size))
}
