import { useId } from "react"

import { controlsFor } from "@/core/presentation"

import { useSession, useSessionState } from "../kit"
import { ToggleGroup, ToggleGroupItem } from "../primitives"
import { StatusPreview } from "../timeline"
import { PreviewExceptions } from "./PreviewSettings"

type Control = ReturnType<typeof controlsFor>[number]

function Preference({ control }: { readonly control: Control }) {
  const session = useSession()
  const prefs = useSessionState((state) => state.preferences)
  const headingId = useId()
  const hintId = useId()
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <h3 id={headingId}>{control.title}</h3>
      <p id={hintId} className="settings-hint">{control.hint}</p>
      <ToggleGroup
        type="single"
        variant="outline"
        className="w-full items-stretch"
        aria-label={control.title}
        value={control.selected}
        onValueChange={(id) => {
          const choice = control.choices.find((option) => option.id === id)
          if (choice) session.changePreferences(choice.change)
        }}
      >
        {control.choices.map(({ id, label }) => (
          <ToggleGroupItem key={id} value={id} className="h-auto min-h-9 min-w-0 pointer-coarse:min-h-11 flex-1 px-1.5 py-1 whitespace-normal">
            {label}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
      {control.key === "statusMessages" && <StatusPreview mode={prefs.statusMessages} />}
      {control.key === "linkPreviews" && <PreviewExceptions />}
    </div>
  )
}

export function PreferenceControls({ section, children }: { readonly section: Control["section"]; readonly children?: React.ReactNode }) {
  const controls = controlsFor(useSessionState((state) => state.preferences), useSessionState((state) => state.support))
  const problem = useSessionState((state) => state.preferencesProblem)
  return (
    <>
      {children}
      {controls.filter((control) => control.section === section).map((control) => <Preference key={control.key} control={control} />)}
      <p className="form-error" role="alert" data-shown={problem === null ? undefined : ""}>{problem}</p>
    </>
  )
}
