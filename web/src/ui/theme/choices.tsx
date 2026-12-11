import { Monitor, Moon, Sun } from "lucide-react"

import { cn, ToggleGroup, ToggleGroupItem } from "../primitives"
import type { Scheme, Theme } from "./catalog"
import { useThemeController, useThemeState } from "./context"
import type { Mode } from "./controller"

const modes: ReadonlyArray<{ id: Mode; label: string; icon: typeof Sun }> = [
  { id: "system", label: "System", icon: Monitor },
  { id: "light", label: "Light", icon: Sun },
  { id: "dark", label: "Dark", icon: Moon },
]

export function SchemeChoice({ className }: { readonly className?: string }) {
  const controller = useThemeController()
  const state = useThemeState()
  const single = state.shown.scheme === "both" ? null : state.shown.scheme
  return (
    <ToggleGroup
      type="single"
      variant="outline"
      size="sm"
      className={cn("w-full", className)}
      aria-label="Light or dark"
      value={single ?? state.choice.mode}
      disabled={single !== null}
      onValueChange={(mode) => {
        if (mode === "system" || mode === "light" || mode === "dark") {
          controller.choose({ mode })
        }
      }}
    >
      {modes.map(({ id, label, icon: Icon }) => (
        <ToggleGroupItem key={id} value={id} className={cn("gap-1.5", id === "system" ? "flex-[1.5]" : "flex-1")}>
          <Icon aria-hidden />
          {id === "system" ? `System (${state.system})` : label}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}

export function ThemeDetails({ className }: { readonly className?: string }) {
  const state = useThemeState()
  const single = state.shown.scheme === "both" ? null : state.shown.scheme
  return (
    <div className={cn("flex h-9 items-center gap-3 overflow-x-auto overflow-y-hidden px-0.5", className)}>
      {state.shown.variations.length > 0 ? <AccentChoice /> : <p className="truncate text-xs text-muted-foreground">One accent colour</p>}
      {single !== null && <p className="ml-auto shrink-0 text-xs text-muted-foreground">{single === "dark" ? "Dark only" : "Light only"}</p>}
    </div>
  )
}

function AccentChoice() {
  const controller = useThemeController()
  const state = useThemeState()
  return (
    <ToggleGroup
      type="single"
      className="shrink-0 gap-2"
      aria-label={`Accent colour of ${state.shown.name}`}
      value={state.variation ?? ""}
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
