import { useId } from "react"

import { textSetting } from "@/core/presentation"
import { ToggleGroup, ToggleGroupItem } from "../primitives"
import { chooseText, isTextSize, textLabels, textSize, textSizes } from "./text"

export function TextSettings() {
  const size = textSize.useValue()
  const headingId = useId()
  const hintId = useId()
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <h3 id={headingId}>{textSetting.title}</h3>
      <p id={hintId} className="settings-hint">{textSetting.hint}</p>
      <ToggleGroup
        type="single"
        variant="outline"
        className="w-full"
        aria-label={textSetting.title}
        value={size}
        onValueChange={(value) => {
          if (isTextSize(value)) {
            chooseText(value)
          }
        }}
      >
        {textSizes.map((choice) => (
          <ToggleGroupItem key={choice} value={choice} className="flex-1 max-[25rem]:px-1" data-size={choice}>
            {textLabels[choice]}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
    </div>
  )
}
