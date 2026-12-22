import type { AutobrrPrompt } from "@/protocol"

import { AutobrrWarning } from "../transport"

type Change = Exclude<AutobrrPrompt["kind"], "revoked">
type Decision = { kind: "asking"; answer: (accept: boolean) => void; valid: () => boolean } | { kind: "saving" | "revoked" }

export function autobrrAccess(show: (prompt: AutobrrPrompt | null) => void, dialogs: boolean) {
  let generation = 0
  let decision: Decision | null = null

  const clear = () => {
    if (!decision) return
    if (decision.kind === "asking") decision.answer(false)
    decision = null
    show(null)
  }

  return {
    reset() {
      generation++
      clear()
    },
    recheck() {
      if (decision?.kind === "asking" && !decision.valid()) clear()
    },
    answer: (accept: boolean) => {
      if (decision?.kind === "asking" && accept) {
        decision.answer(true)
        decision = { kind: "saving" }
      } else if (!accept && decision?.kind !== "saving") clear()
    },
    async run<T>(kind: Change, request: (revision?: string) => Promise<T>, valid = () => true): Promise<T | null> {
      const current = generation
      try {
        return await request()
      } catch (error) {
        if (!(error instanceof AutobrrWarning) || !dialogs) throw error
        if (generation !== current || !valid()) return null
        if (decision) throw new Error("Finish the open autobrr confirmation first.", { cause: error })
        const { network, revision } = error
        const accepted = await new Promise<boolean>((answer) => {
          decision = { kind: "asking", answer, valid }
          show({ kind, network, busy: false })
        })
        if (!accepted || current !== generation) return null
        show({ kind, network, busy: true })
        try {
          const result = await request(revision)
          if (current === generation) {
            decision = { kind: "revoked" }
            show({ kind: "revoked", network })
          }
          return result
        } catch (failure) {
          if (current === generation) clear()
          if (failure instanceof AutobrrWarning) throw new Error("autobrr access changed. Review the change and try again.", { cause: failure })
          throw failure
        }
      }
    },
  }
}
