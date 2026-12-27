import { useId, type ReactNode } from "react"

import { textLabels, textSetting, textSizeFor, textSizes } from "@/core/presentation"
import { useSession } from "../kit"
import { ToggleGroup, ToggleGroupItem } from "../primitives"
import { SettingHeading } from "./SettingHeading"
import { useTextSize } from "./text"

export function TextSettings({ scope }: { readonly scope: ReactNode }) {
  const session = useSession()
  const size = useTextSize()
  const headingId = useId()
  const hintId = useId()
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <SettingHeading id={headingId} title={textSetting.title} scope={scope} />
      <p id={hintId} className="settings-hint">{textSetting.hint}</p>
      <ToggleGroup
        type="single"
        variant="outline"
        className="w-full"
        aria-label={textSetting.title}
        value={size}
        onValueChange={(value) => {
          if (value !== "") session.chooseAppearance({ size: textSizeFor(value) })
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
