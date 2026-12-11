import { useId } from "react"

import { useSession, useSessionState } from "../kit"
import { ToggleGroup, ToggleGroupItem } from "../primitives"

export function NetworkIconSettings() {
  const session = useSession()
  const shown = useSessionState((state) => state.preferences.networkIcons)
  const headingId = useId()
  const hintId = useId()
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <h3 id={headingId}>Network icons</h3>
      <p id={hintId} className="settings-hint">
        blabbrr gets each network’s icon from its website about once a month. With names only, blabbrr never visits those websites. This applies on all your devices.
      </p>
      <ToggleGroup
        type="single"
        variant="outline"
        className="w-full"
        aria-label="Network icons"
        value={shown ? "icons" : "names"}
        onValueChange={(value) => {
          if (value !== "") {
            session.changePreferences({ networkIcons: value === "icons" })
          }
        }}
      >
        <ToggleGroupItem value="icons" className="flex-1">
          Website icons
        </ToggleGroupItem>
        <ToggleGroupItem value="names" className="flex-1">
          Names only
        </ToggleGroupItem>
      </ToggleGroup>
    </div>
  )
}
