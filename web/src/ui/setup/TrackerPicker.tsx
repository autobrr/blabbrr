import { ChevronDown } from "lucide-react"
import { useId, useLayoutEffect, useRef, useState } from "react"

import type { Preset } from "@/protocol"

import { useMediaQuery } from "../kit"
import { cn, Command, CommandEmpty, CommandInput, CommandItem, CommandList, Popover, PopoverAnchor, PopoverContent } from "../primitives"
import { trackerChoices } from "@/core/presentation"

type Props = {
  readonly trackers: readonly Preset[]
  readonly onPick: (tracker: Preset) => void
}

const label = "Your tracker"

export function TrackerPicker({ trackers, onPick }: Props) {
  const fine = useMediaQuery("(hover: hover) and (pointer: fine)")
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState("")
  const field = useRef<HTMLDivElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const hintId = useId()

  useLayoutEffect(() => {
    input.current?.setAttribute("aria-expanded", String(open))
  })

  return (
    <Command loop shouldFilter={false} label={label} className="grid h-auto gap-1.5 overflow-visible rounded-none bg-transparent p-4">
      <p aria-hidden className="text-sm leading-none font-medium" onClick={() => input.current?.focus()}>
        {label}
      </p>
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverAnchor asChild>
          <div
            ref={field}
            className="flex h-10 pointer-coarse:h-12 items-center rounded-md border border-input pr-1 shadow-xs transition-[color,box-shadow] focus-within:border-ring focus-within:ring-[3px] focus-within:ring-ring/50 dark:bg-input/30"
            onClick={() => {
              input.current?.focus()
              setOpen(true)
            }}
          >
            <CommandInput
              ref={input}
              autoFocus={fine}
              wrapperClassName="h-full min-w-0 flex-1 border-0"
              placeholder="Find your tracker"
              aria-describedby={hintId}
              value={query}
              onValueChange={(text) => { setQuery(text); setOpen(true) }}
              onKeyDown={(event) => {
                if (!open && (event.key === "ArrowDown" || event.key === "ArrowUp" || event.key === "Enter")) {
                  event.preventDefault()
                  setOpen(true)
                }
              }}
            />
            <button
              type="button"
              tabIndex={-1}
              aria-label={open ? "Hide the list" : "Show the list"}
              className="grid size-8 pointer-coarse:size-11 shrink-0 place-items-center rounded-sm text-muted-foreground hover:bg-accent hover:text-accent-foreground"
              onClick={(event) => {
                event.stopPropagation()
                if (fine) {
                  input.current?.focus()
                }
                setOpen(!open)
              }}
            >
              <ChevronDown aria-hidden className={cn("size-4 transition-transform duration-120", open && "rotate-180")} />
            </button>
          </div>
        </PopoverAnchor>
        <PopoverContent
          align="start"
          collisionPadding={16}
          className="w-(--radix-popover-trigger-width) p-0"
          onOpenAutoFocus={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => event.preventDefault()}
          onMouseDown={(event) => event.preventDefault()}
          onInteractOutside={(event) => {
            if (event.target instanceof Node && field.current?.contains(event.target) === true) {
              event.preventDefault()
            }
          }}
        >
          <CommandList label={label} className="max-h-[min(20rem,var(--radix-popover-content-available-height))] p-1">
            <CommandEmpty>No tracker in the list has that name.</CommandEmpty>
            {trackerChoices(trackers, open, query).map(({ tracker }) => (
              <CommandItem key={tracker.id} value={tracker.id} onSelect={() => onPick(tracker)} className="pointer-coarse:min-h-11">
                <span className="truncate">{tracker.name}</span>
                <span className="ml-auto shrink-0 text-xs text-muted-foreground">{tracker.network}</span>
              </CommandItem>
            ))}
          </CommandList>
        </PopoverContent>
      </Popover>
      <p id={hintId} className="text-xs text-muted-foreground">
        {trackers.length} trackers, each with its server already filled in.
      </p>
    </Command>
  )
}
