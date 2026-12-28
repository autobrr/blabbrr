import { Check, LoaderCircle } from "lucide-react"
import { Fragment, useEffect, useState, type CSSProperties } from "react"

import { Button, cn, Command, commandScore, CommandEmpty, CommandInput, CommandItem, CommandList, Kbd, Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle, dialogFocus } from "../primitives"
import { appearance, appearanceKeys, catalog, layout, matchingThemes } from "@/core/presentation"
import { SchemeChoice, Swatch, ThemeDetails } from "./choices"
import { useThemeController, useThemeState } from "./context"

type Props = {
  readonly open: boolean
  readonly side: "right" | "bottom"
  readonly touch: boolean
  readonly scopeOf: (theme: string) => string | null
  readonly onClose: () => void
}

const layoutTokens = ["--font-sans", "--font-serif", "--font-mono", "--tracking-normal", "--spacing"] as const

function layoutInUse(): CSSProperties {
  const style = getComputedStyle(document.documentElement)
  const held: Record<string, string> = { fontFamily: "var(--font-sans)", letterSpacing: "var(--tracking-normal, normal)" }
  for (const token of layoutTokens) {
    const value = style.getPropertyValue(token).trim()
    if (value !== "") {
      held[token] = value
    }
  }
  return held
}

export function ThemePicker({ open, side, touch, scopeOf, onClose }: Props) {
  const focus = dialogFocus()
  return (
    <Sheet open={open} onOpenChange={(next) => !next && onClose()}>
      <SheetContent
        {...focus}
        side={side}
        showCloseButton={false}
        overlayClassName="bg-transparent"
        data-panel="appearance"
        style={side === "right" ? { width: `min(${String(layout.themeWidth)}rem, 100vw)` } : { height: `${String(layout.themeHeight)}dvh` }}
        className={cn("gap-0 p-0 shadow-xl", side === "right" ? "sm:max-w-none" : "rounded-t-xl")}
      >
        {open && <PickerBody touch={touch} scopeOf={scopeOf} onClose={onClose} />}
      </SheetContent>
    </Sheet>
  )
}

function PickerBody({ touch, scopeOf, onClose }: Omit<Props, "open" | "side">) {
  const controller = useThemeController()
  const state = useThemeState()
  const [highlighted, setHighlighted] = useState<string | null>(null)
  const [held] = useState(layoutInUse)
  const [query, setQuery] = useState("")

  useEffect(() => {
    if (highlighted === null) return
    const timer = setTimeout(() => controller.preview(highlighted), layout.themePreviewMs)
    return () => clearTimeout(timer)
  }, [controller, highlighted])

  useEffect(() => () => controller.preview(null), [controller])

  const scope = scopeOf(state.shown.id)
  const pinned = state.choice.mode === "system" ? null : state.choice.mode

  return (
    <div className="contents" style={held}>
      <SheetHeader className="gap-1 border-b p-4">
        <SheetTitle>{appearance.title}</SheetTitle>
        <SheetDescription>{touch ? "Tap a theme to use it." : appearance.hint}</SheetDescription>
        <SchemeChoice className="mt-3" />
        <ThemeDetails className="mt-2" />
        {scope !== null && <p className="mt-1 text-xs text-muted-foreground" data-quick-scope="">{scope}</p>}
      </SheetHeader>
      <Command shouldFilter={false} value={highlighted ?? state.chosen.id} onValueChange={setHighlighted} loop disablePointerSelection={touch} className="min-h-0 flex-1 rounded-none bg-transparent">
        <CommandInput data-first-field={touch ? undefined : ""} value={query} onValueChange={setQuery} placeholder={appearance.search} aria-label={appearance.search} />
        <CommandList className="max-h-none flex-1 p-1">
          <CommandEmpty>{appearance.empty}</CommandEmpty>
          {matchingThemes(commandScore, catalog.themes, query).map((theme) => (
            <CommandItem
              key={theme.id}
              value={theme.id}
              className="gap-3 py-2"
              onSelect={() => {
                controller.choose({ theme: theme.id })
                if (touch) {
                  setHighlighted(null)
                } else {
                  onClose()
                }
              }}
            >
              <Swatch theme={theme} scheme={pinned ?? state.system} />
              <span className="grid min-w-0 flex-1">
                <span className="truncate font-medium">{theme.name}</span>
                <span className="truncate text-xs text-muted-foreground">{state.failed === theme.id ? "This theme could not be loaded. The one before it stays." : theme.description}</span>
              </span>
              {theme.scheme !== "both" && <span className="shrink-0 text-xs text-muted-foreground">{theme.scheme} only</span>}
              {state.loading === theme.id && <LoaderCircle className="animate-spin" aria-label="Loading" />}
              {state.chosen.id === theme.id && <Check aria-label={appearance.inUse} />}
            </CommandItem>
          ))}
        </CommandList>
      </Command>
      {touch ? (
        <div className="border-t px-4 pt-3 pb-[max(0.75rem,var(--bottom-inset))]">
          <Button data-first-field="" className="w-full" onClick={onClose}>
            Done
          </Button>
        </div>
      ) : (
        <p className="flex items-center gap-1.5 border-t px-4 py-2.5 text-xs text-muted-foreground">
          {appearanceKeys.map(({ keys, meaning }) => (
            <Fragment key={meaning}>
              {keys.map((key) => <Kbd key={key}>{key}</Kbd>)}
              <span className="not-last:mr-2">{meaning}</span>
            </Fragment>
          ))}
        </p>
      )}
    </div>
  )
}
