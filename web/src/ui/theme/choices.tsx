import { Monitor, Moon, Sun } from "lucide-react"
import type { ReactNode } from "react"

import { cn, ToggleGroup, ToggleGroupItem } from "../primitives"
import { appearance, groupLabels, themeModes, type Scheme, type Theme } from "@/core/presentation"
import { useThemeController, useThemeState } from "./context"

const icons = { system: Monitor, light: Sun, dark: Moon }

export function SchemeChoice({ className }: { readonly className?: string }) {
  const controller = useThemeController()
  const state = useThemeState()
  const modes = themeModes(state.shown, state.choice.mode, state.system)
  return (
    <ToggleGroup
      type="single"
      variant="outline"
      size="sm"
      className={cn("w-full", className)}
      aria-label={groupLabels.scheme}
      value={modes.selected}
      disabled={modes.locked}
      onValueChange={(mode) => {
        if (mode === "system" || mode === "light" || mode === "dark") {
          controller.choose({ mode })
        }
      }}
    >
      {modes.buttons.map(({ id, label }) => {
        const Icon = icons[id]
        return (
          <ToggleGroupItem key={id} value={id} className={cn("gap-1.5", id === "system" ? "flex-[1.5]" : "flex-1")}>
            <Icon aria-hidden />
            {label}
          </ToggleGroupItem>
        )
      })}
    </ToggleGroup>
  )
}

export function SchemeRestriction({ className }: { readonly className?: string }) {
  const state = useThemeState()
  const { restriction } = themeModes(state.shown, state.choice.mode, state.system)
  return restriction !== null && <p className={cn("text-xs text-muted-foreground", className)} data-scheme-restriction="">{restriction}</p>
}

export function ThemeDetails({ className, children = <SchemeRestriction className="ml-auto shrink-0" /> }: { readonly className?: string; readonly children?: ReactNode }) {
  const state = useThemeState()
  const modes = themeModes(state.shown, state.choice.mode, state.system)
  return (
    <div className={cn("flex h-9 items-center gap-3 overflow-x-auto overflow-y-hidden px-0.5", className)}>
      {state.shown.variations.length > 0 ? <AccentChoice label={modes.accents} /> : <p className="truncate text-xs text-muted-foreground">{appearance.singleAccent}</p>}
      {children}
    </div>
  )
}

function AccentChoice({ label }: { readonly label: string }) {
  const controller = useThemeController()
  const state = useThemeState()
  return (
    <ToggleGroup
      type="single"
      className="shrink-0 gap-2"
      aria-label={label}
      value={state.variation ?? ""}
      disabled={!state.canEditAccent}
      onValueChange={(variation) => {
        if (variation !== "") {
          controller.choose({ theme: state.shown.id, variation })
        }
      }}
    >
      {state.shown.variations.map((variation) => (
        <ToggleGroupItem
          key={variation.id}
          value={variation.id}
          aria-label={variation.id}
          title={variation.id}
          className="size-7 min-w-0 rounded-full p-0 data-[state=on]:ring-2 data-[state=on]:ring-ring data-[state=on]:ring-offset-2 data-[state=on]:ring-offset-background"
          style={{ backgroundColor: variation[state.scheme] }}
        />
      ))}
    </ToggleGroup>
  )
}

export function Swatch({ theme, scheme }: { readonly theme: Theme; readonly scheme: Scheme }) {
  const colours = theme.swatch[scheme] ?? theme.swatch.light ?? theme.swatch.dark
  if (colours === undefined) {
    return null
  }
  return (
    <span
      aria-hidden
      className="flex h-8 w-12 shrink-0 overflow-hidden rounded-md border text-[0.7rem] leading-none font-semibold"
      style={{ backgroundColor: colours.background, color: colours.foreground }}
    >
      <span className="h-full w-3" style={{ backgroundColor: colours.sidebar }} />
      <span className="flex flex-1 items-center justify-center gap-1">
        Aa
        <span className="size-1.5 rounded-full" style={{ backgroundColor: colours.primary }} />
      </span>
    </span>
  )
}
