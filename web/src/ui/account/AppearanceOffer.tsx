import { useId } from "react"

import { appearanceOffer } from "@/core/presentation"
import { useSession, useSessionState } from "../kit"
import { Button } from "../primitives"

export function AppearanceOffer() {
  const session = useSession()
  const titleId = useId()
  const hintId = useId()
  const offer = useSessionState((state) => state.appearance.offer)
  const panel = appearanceOffer(offer)
  if (!panel) return null
  return (
    <main className="gate">
      <section
        className="gate-card"
        data-appearance-offer=""
        aria-labelledby={titleId}
        aria-describedby={hintId}
        onKeyDown={(event) => {
          if (event.key === "Escape") void session.answerAppearance("later")
        }}
      >
        <p className="brand">blabbrr</p>
        <h1 id={titleId} className="gate-title">{panel.title}</h1>
        <p id={hintId} className="setup-hint">{panel.hint}</p>
        {panel.actions.map(({ answer, label }) => (
          <Button
            key={answer}
            type="button"
            variant={answer === "keep" ? "default" : "outline"}
            className="focus-visible:ring-0 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            autoFocus={answer === "keep"}
            onClick={() => { void session.answerAppearance(answer) }}
          >
            {label}
          </Button>
        ))}
      </section>
    </main>
  )
}
