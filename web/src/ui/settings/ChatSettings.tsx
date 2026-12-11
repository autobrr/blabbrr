import { useId } from "react"

import { statusModes, type StatusMode } from "@/protocol"

import { useSession, useSessionState } from "../kit"
import { ToggleGroup, ToggleGroupItem } from "../primitives"
import { StatusPreview } from "../timeline"

const choices: Readonly<Record<StatusMode, string>> = { grouped: "Group them", each: "Show each", hidden: "Hide" }

const summaries: Readonly<Record<StatusMode, string>> = {
  grouped: "Joins and leaves grouped",
  each: "Joins and leaves one by one",
  hidden: "Joins and leaves hidden",
}

function isMode(value: string): value is StatusMode {
  return (statusModes as readonly string[]).includes(value)
}

export function ChatSettings() {
  const session = useSession()
  const mode = useSessionState((state) => state.preferences.statusMessages)
  const problem = useSessionState((state) => state.preferencesProblem)
  const headingId = useId()
  const hintId = useId()
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <h3 id={headingId}>Joins and leaves</h3>
      <p id={hintId} className="settings-hint">
        People joining, leaving and quitting, nick changes and mode changes. Kicks and topic changes always show. This applies on all your devices.
      </p>
      <ToggleGroup
        type="single"
        variant="outline"
        className="w-full"
        aria-label="Joins and leaves"
        value={mode}
        onValueChange={(value) => {
          if (isMode(value)) {
            session.changePreferences({ statusMessages: value })
          }
        }}
      >
        {statusModes.map((choice) => (
          <ToggleGroupItem key={choice} value={choice} className="flex-1">
            {choices[choice]}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
      <p className="form-error" role="alert" data-shown={problem === null ? undefined : ""}>
        {problem}
      </p>
      <StatusPreview mode={mode} />
    </div>
  )
}

export function useChatSummary(): string {
  return summaries[useSessionState((state) => state.preferences.statusMessages)]
}
