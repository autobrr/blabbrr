import { useId } from "react"

import { useSession, useSessionState } from "../kit"
import { ToggleGroup, ToggleGroupItem } from "../primitives"

export function MutedSettings() {
  const session = useSession()
  const gathered = useSessionState((state) => state.preferences.gatherMuted)
  const headingId = useId()
  const hintId = useId()
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <h3 id={headingId}>Muted networks</h3>
      <p id={hintId} className="settings-hint">
        Gathered, they wait folded away in a Muted group at the end of the list, so the networks you follow get the room. This applies on all your devices.
      </p>
      <ToggleGroup
        type="single"
        variant="outline"
        className="w-full"
        aria-label="Muted networks"
        value={gathered ? "gathered" : "kept"}
        onValueChange={(value) => {
          if (value !== "") {
            session.changePreferences({ gatherMuted: value === "gathered" })
          }
        }}
      >
        <ToggleGroupItem value="gathered" className="flex-1">
          Gathered at the end
        </ToggleGroupItem>
        <ToggleGroupItem value="kept" className="flex-1">
          Left in their place
        </ToggleGroupItem>
      </ToggleGroup>
    </div>
  )
}
