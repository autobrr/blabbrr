import { Check, LoaderCircle } from "lucide-react"
import { useEffect, useState, type CSSProperties } from "react"

import { Button, cn, Command, CommandEmpty, CommandInput, CommandItem, CommandList, Kbd, Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle, useReturnFocus } from "../primitives"
import { catalog } from "./catalog.gen"
import { SchemeChoice, Swatch, ThemeDetails } from "./choices"
import { useThemeController, useThemeState } from "./context"

type Props = {
  readonly open: boolean
  readonly side: "right" | "bottom"
  readonly touch: boolean
  readonly onClose: () => void
}

const previewDwellMs = 110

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

export function ThemePicker({ open, side, touch, onClose }: Props) {
  const focus = useReturnFocus()
  return (
    <Sheet open={open} onOpenChange={(next) => !next && onClose()}>
      <SheetContent
        {...focus}
        side={side}
        showCloseButton={false}
        overlayClassName="bg-transparent"
        data-panel="appearance"
        className={cn("gap-0 p-0 shadow-xl", side === "right" ? "w-[min(24rem,100vw)] sm:max-w-none" : "h-[72dvh] rounded-t-xl")}
      >
        {open && <PickerBody touch={touch} onClose={onClose} />}
      </SheetContent>
    </Sheet>
  )
}

function PickerBody({ touch, onClose }: { touch: boolean; onClose: () => void }) {
  const controller = useThemeController()
  const state = useThemeState()
  const [highlighted, setHighlighted] = useState(state.chosen.id)
  const [layout] = useState(layoutInUse)

  useEffect(() => {
    const timer = setTimeout(() => controller.preview(highlighted), previewDwellMs)
    return () => clearTimeout(timer)
  }, [controller, highlighted])

  useEffect(() => () => controller.preview(null), [controller])

  const pinned = state.choice.mode === "system" ? null : state.choice.mode

  return (
    <div className="contents" style={layout}>
      <SheetHeader className="gap-1 border-b p-4">
        <SheetTitle>Appearance</SheetTitle>
        <SheetDescription>{touch ? "Tap a theme to use it." : "Move through the list to try a theme on. It is kept when you pick it."}</SheetDescription>
        <SchemeChoice className="mt-3" />
        <ThemeDetails className="mt-2" />
      </SheetHeader>
      <Command value={highlighted} onValueChange={setHighlighted} loop disablePointerSelection={touch} className="min-h-0 flex-1 rounded-none bg-transparent">
        <CommandInput autoFocus={!touch} placeholder="Find a theme" aria-label="Find a theme" />
        <CommandList className="max-h-none flex-1 p-1">
          <CommandEmpty>No theme has that name.</CommandEmpty>
          {catalog.themes.map((theme) => (
            <CommandItem
              key={theme.id}
              value={theme.id}
              keywords={[theme.name]}
              className="gap-3 py-2"
              onSelect={() => {
                controller.choose({ theme: theme.id })
                if (touch) {
                  setHighlighted(theme.id)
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
              {state.chosen.id === theme.id && <Check aria-label="In use" />}
            </CommandItem>
          ))}
        </CommandList>
      </Command>
      {touch ? (
        <div className="border-t px-4 pt-3 pb-[max(0.75rem,var(--bottom-inset))]">
          <Button className="w-full" onClick={onClose}>
            Done
          </Button>
        </div>
      ) : (
        <p className="flex items-center gap-1.5 border-t px-4 py-2.5 text-xs text-muted-foreground">
          <Kbd>↑</Kbd>
          <Kbd>↓</Kbd>
          <span className="mr-2">try on</span>
          <Kbd>Enter</Kbd>
          <span className="mr-2">keep</span>
          <Kbd>Esc</Kbd>
          <span>go back</span>
        </p>
      )}
    </div>
  )
}
