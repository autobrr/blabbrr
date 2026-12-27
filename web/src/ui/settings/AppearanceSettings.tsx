import { ChevronRight } from "lucide-react"
import { useEffect, useId, useLayoutEffect, useRef, type ReactNode } from "react"

import { appearance, appearanceHeadings, appearanceOffer, appearanceScopes, appearanceShare, catalog, chatFontFor, chatFontLabels, chatFontPanel, toolLabels, type ChatFont, type SettingScope } from "@/core/presentation"

import { useSession, useSessionState } from "../kit"
import { Button, ToggleGroup, ToggleGroupItem } from "../primitives"
import { SchemeChoice, SchemeRestriction, Swatch, ThemeDetails, useChatFont, useThemeState } from "../theme"
import { FontPreview } from "../timeline"
import { SettingHeading } from "./SettingHeading"
import { TextSettings } from "./TextSettings"

export function AppearanceSettings({ onThemes }: { readonly onThemes: () => void }) {
  const appearance = useSessionState((state) => state.appearance)
  const support = useSessionState((state) => state.support)
  const scopes = appearanceScopes(catalog, { appearance, support })
  return (
    <>
      <PreviousAppearance />
      <ThemeSettings onThemes={onThemes} scopes={scopes} />
      <TextSettings scope={scopes && <ScopeChoice name="size" scope={scopes.size} />} />
      <FontSettings scope={scopes && <ScopeChoice name="font" scope={scopes.font} />} />
      <ShareSettings />
    </>
  )
}

function ScopeChoice({ name, scope: { setting, label, scope, choices } }: { readonly name: string; readonly scope: SettingScope }) {
  const session = useSession()
  return (
    <ToggleGroup
      type="single"
      size="sm"
      spacing={2}
      className="-mx-1 -my-1 w-auto flex-wrap gap-y-0 pointer-coarse:-my-2.5"
      aria-label={label}
      data-scope={name}
      value={scope}
      onValueChange={(id) => {
        const chosen = choices.find((choice) => choice.id === id)
        if (chosen) session.scopeAppearance(setting, chosen.id)
      }}
    >
      {choices.map((choice) => (
        <ToggleGroupItem
          key={choice.id}
          value={choice.id}
          className="group/scope px-1 text-muted-foreground hover:bg-transparent hover:text-foreground data-[state=on]:bg-transparent data-[state=on]:text-foreground pointer-coarse:h-11"
          data-scope-choice={choice.id}
        >
          <span aria-hidden className="size-3.5 shrink-0 rounded-full border border-current group-data-[state=on]/scope:border-4" />
          <span>{choice.label}</span>
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}

function ShareSettings() {
  const session = useSession()
  const appearance = useSessionState((state) => state.appearance)
  const support = useSessionState((state) => state.support)
  const panel = appearanceShare({ appearance, support })
  const headingId = useId()
  const hintId = useId()
  if (!panel) return null
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId} data-appearance-share={panel.state}>
      <h3 id={headingId}>{panel.title}</h3>
      <p id={hintId} className="settings-hint">{panel.hint}</p>
      <p className="settings-hint" role="status" data-share-status="" hidden={panel.status === null}>{panel.status}</p>
      <p className="form-error" role="alert" data-shown={panel.problem === null ? undefined : ""}>{panel.problem}</p>
      {panel.action !== null && (
        <Button type="button" variant="outline" aria-disabled={panel.busy} onClick={session.shareAppearance}>{panel.action}</Button>
      )}
    </div>
  )
}

function PreviousAppearance() {
  const session = useSession()
  const panel = appearanceOffer(useSessionState((state) => state.appearance.offer))
  const headingId = useId()
  if (!panel) return null
  return (
    <div className="setting" role="group" aria-labelledby={headingId} data-appearance-offer="">
      <h3 id={headingId}>{panel.title}</h3>
      <p className="settings-hint">{panel.hint}</p>
      <div className="grid grid-cols-2 gap-2">
        {panel.actions.map(({ answer, label }) => (
          <Button key={answer} type="button" variant={answer === "keep" ? "default" : "outline"} onClick={() => { void session.answerAppearance(answer) }}>{label}</Button>
        ))}
      </div>
    </div>
  )
}

function ThemeSettings({ onThemes, scopes }: { readonly onThemes: () => void; readonly scopes: ReturnType<typeof appearanceScopes> }) {
  const { chosen, shown, scheme } = useThemeState()
  const theme = (
    <Button type="button" variant="outline" className="h-auto w-full justify-start gap-3 px-3 py-2" aria-haspopup="dialog" data-theme-button="" onClick={onThemes}>
      <Swatch theme={chosen} scheme={scheme} />
      <span className="grid min-w-0 flex-1 text-start">
        <span className="truncate font-medium">{chosen.name}</span>
        <span className="truncate text-xs font-normal text-muted-foreground">{toolLabels.themes}</span>
      </span>
      <ChevronRight aria-hidden />
    </Button>
  )
  const mode = <SchemeChoice className={(scopes ? "[&>button]:h-9 " : "") + "@max-[25rem]:[&>button]:flex-auto @max-[25rem]:[&>button]:gap-1 @max-[25rem]:[&>button]:px-1"} />
  if (!scopes) {
    return (
      <ThemeSetting title={appearance.theme} scope={null}>
        {theme}
        {mode}
        {(chosen.variations.length > 0 || chosen.scheme !== "both") && <ThemeDetails />}
      </ThemeSetting>
    )
  }
  return (
    <>
      <ThemeSetting title={appearance.theme} scope={<ScopeChoice name="theme" scope={scopes.theme} />}>{theme}</ThemeSetting>
      <ThemeSetting title={appearanceHeadings.mode} scope={<ScopeChoice name="mode" scope={scopes.mode} />}>
        {mode}
        <SchemeRestriction />
      </ThemeSetting>
      {scopes.accent && shown.id === chosen.id && (
        <ThemeSetting title={appearanceHeadings.accent} scope={<ScopeChoice name="accent" scope={scopes.accent} />}>
          <ThemeDetails>{null}</ThemeDetails>
        </ThemeSetting>
      )}
    </>
  )
}

function ThemeSetting({ title, scope, children }: { readonly title: string; readonly scope: ReactNode; readonly children: ReactNode }) {
  const headingId = useId()
  return (
    <div className="setting @container" role="group" aria-labelledby={headingId}>
      <SettingHeading id={headingId} title={title} scope={scope} />
      {children}
    </div>
  )
}

function FontSettings({ scope }: { readonly scope: ReactNode }) {
  const { saved, trial, controller } = useChatFont()
  const panel = chatFontPanel(saved, trial)
  const headingId = useId()
  const hintId = useId()
  const actions = useRef<HTMLDivElement>(null)
  const problem = useRef<HTMLParagraphElement>(null)
  const choices = useRef<HTMLDivElement>(null)
  useEffect(() => controller.cancel, [controller])
  useLayoutEffect(() => {
    if (trial?.status === "ready") actions.current?.scrollIntoView({ block: "nearest" })
    if (trial?.status === "failed") problem.current?.scrollIntoView({ block: "nearest" })
  }, [trial])

  const settle = (id: ChatFont["id"], act: () => void) => {
    choices.current?.querySelector<HTMLElement>(`[data-font="${id}"]`)?.focus({ preventScroll: true })
    act()
  }

  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <SettingHeading id={headingId} title={chatFontLabels.title} hint={{ id: hintId, text: chatFontLabels.hint }} scope={scope} />
      <ToggleGroup
        ref={choices}
        type="single"
        variant="outline"
        spacing={1.5}
        className="grid w-full grid-cols-2"
        aria-label={chatFontLabels.title}
        value={panel.selected}
        onValueChange={(id) => {
          if (id !== "") controller.attempt(chatFontFor(id).id)
        }}
      >
        {panel.choices.map(({ id, label }) => (
          <ToggleGroupItem key={id} value={id} data-font={id} className="max-[25rem]:px-0.5">
            {label}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
      <p ref={problem} className="form-error" role="alert" data-shown={panel.problem === null ? undefined : ""}>{panel.problem}</p>
      <FontPreview font={panel.shown} />
      <div ref={actions} className="sheet-actions">
        <Button type="button" variant="outline" disabled={!panel.trying} onClick={() => settle(saved, controller.cancel)}>{chatFontLabels.cancel}</Button>
        <Button type="button" disabled={!panel.ready} onClick={() => settle(panel.selected, controller.keep)}>{panel.keep}</Button>
      </div>
    </div>
  )
}
