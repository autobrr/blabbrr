import { useId } from "react"

import { ToggleGroup, ToggleGroupItem } from "../primitives"
import { chooseText, isTextSize, textLabels, textSize, textSizes } from "./text"

export function TextSettings() {
  const size = textSize.useValue()
  const headingId = useId()
  const hintId = useId()
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <h3 id={headingId}>Text size</h3>
      <p id={hintId} className="settings-hint">
        Everything grows or shrinks with it: messages, the channel list and the menus. This applies on this device only.
      </p>
      <ToggleGroup
        type="single"
        variant="outline"
        className="w-full"
        aria-label="Text size"
        value={size}
        onValueChange={(value) => {
          if (isTextSize(value)) {
            chooseText(value)
          }
        }}
      >
        {textSizes.map((choice) => (
          <ToggleGroupItem key={choice} value={choice} className="flex-1" data-size={choice}>
            {textLabels[choice]}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
    </div>
  )
}
