import { ChevronDown, Smile, X } from "lucide-react"
import { useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react"
import { flushSync } from "react-dom"

import { emojiPicker, layout } from "@/core/presentation"

import { TextInput, useMediaQuery, useSession } from "../kit"
import { Drawer, DrawerContent, DrawerTitle, Popover, PopoverAnchor, PopoverContent } from "../primitives"
import { useEmojiTap } from "./useEmojiTap"
import { useEmojiCatalog } from "./useEmojiCatalog"

type Props = {
  input: RefObject<HTMLTextAreaElement | null>
  trigger: RefObject<HTMLButtonElement | null>
  recent: readonly string[]
  tone: number
  onPick: (base: string, start: number, end: number) => void
}

export function EmojiPicker({ input, trigger, recent, tone, onPick }: Props) {
  const tap = useEmojiTap()
  const small = !useMediaQuery("(min-width: " + String(layout.split) + "rem)")
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState("")
  const [category, setCategory] = useState(0)
  const [tones, setTones] = useState(false)
  const [hint, setHint] = useState("")
  const session = useSession()
  const picked = useRef(false)
  const search = useRef<HTMLInputElement>(null)
  const grid = useRef<HTMLDivElement>(null)
  const selection = useRef<{ text: string; start: number; end: number } | null>(null)
  useLayoutEffect(() => { grid.current?.scrollTo(0, 0) }, [category, query])
  const { data: catalog, isError } = useEmojiCatalog(open)
  const panel = useMemo(() => open && catalog ? emojiPicker(catalog, query, category, recent, tone) : null, [open, catalog, query, category, recent, tone])
  useLayoutEffect(() => {
    if (open && catalog && !small) search.current?.focus({ preventScroll: true })
  }, [open, catalog, small])
  const tiles = useMemo(() => panel?.items.map(item => (
    <button type="button" key={item.base} data-base={item.base} aria-label={item.title}
      onFocus={small ? undefined : () => setHint(item.title)}
      onPointerEnter={small ? undefined : () => setHint(item.title)}>{item.glyph}</button>
  )), [panel, small])
  const close = () => setOpen(false)
  const resume = (event: Event) => {
    event.preventDefault()
    const field = input.current
    const original = selection.current
    selection.current = null
    if (small && field && original?.text === field.value) field.setSelectionRange(original.start, original.end)
    const target = small && !picked.current ? trigger : input
    target.current?.focus({ preventScroll: true })
  }
  const pick = (base: string, multiple: boolean) => {
    const field = input.current
    if (!field) return
    const original = selection.current
    if (original?.text === field.value) onPick(base, original.start, original.end)
    else onPick(base, field.selectionStart, field.selectionEnd)
    selection.current = null
    if (!multiple) {
      picked.current = true
      if (small) flushSync(close)
      else close()
      field.focus({ preventScroll: true })
    }
  }
  const chooseCategory = (id: number) => {
    setCategory(id)
    setQuery("")
    setHint("")
  }
  const capture = () => {
    const field = input.current
    selection.current = field && { text: field.value, start: field.selectionStart, end: field.selectionEnd }
  }
  const toggle = () => {
    picked.current = false
    input.current?.blur()
    setQuery("")
    setCategory(0)
    setTones(false)
    setHint("")
    setOpen(!open)
  }
  const triggerTap = useEmojiTap(toggle)
  const button = (
    <button type="button" ref={trigger} className="icon-button emoji-button" aria-label="Choose emoji" title="Choose emoji"
      aria-haspopup="dialog" aria-expanded={open}
      {...triggerTap}
      onTouchStart={event => {
        capture()
        triggerTap.onTouchStart(event)
      }}
      onClick={() => { capture(); toggle() }}>
      <Smile size={19} aria-hidden />
    </button>
  )
  const content = !panel ? (
    <div role="status" className="emoji-panel">
      {isError ? "Couldn’t load emoji. Close the picker and try again." : "Loading emoji…"}
      <button type="button" onClick={close}>Close</button>
    </div>
  ) : (
    <div className="emoji-panel">
      <div className="emoji-header flex items-center gap-2">
        <TextInput ref={search} className="focus-visible:ring-0 focus-visible:outline-2 focus-visible:outline-ring" placeholder="Search emoji" aria-label="Search emoji"
          value={query} onChange={event => {
            setQuery(event.target.value)
            setTones(false)
            setHint("")
          }}
          onKeyDown={event => {
            if (event.key === "Enter" && !event.nativeEvent.isComposing) {
              event.preventDefault()
              const first = panel.items[0]
              if (first) pick(first.base, false)
            }
          }} />
        <button type="button" className="icon-button" aria-label="Skin tone" title="Skin tone" aria-expanded={tones}
          onClick={() => setTones(!tones)}>{panel.tones[tone]?.glyph}<ChevronDown size={14} /></button>
        <button type="button" className="icon-button" aria-label="Close emoji picker" onClick={close}><X size={17} /></button>
      </div>
      {small && !tones && panel.categories.length > 0 ? (
        <label className="emoji-select">
          <select aria-label="Emoji category" value={panel.categories.find(item => item.selected)?.id}
            onChange={event => chooseCategory(Number(event.target.value))}>
            {panel.categories.map(item => <option key={item.id} value={item.id}>{item.icon} {item.label}</option>)}
          </select>
          <ChevronDown size={16} aria-hidden />
        </label>
      ) : <div className="emoji-categories" data-vaul-no-drag="" role="group" aria-label={tones ? "Skin tones" : "Emoji categories"}>
        {tones ? panel.tones.map(item => (
          <button type="button" key={item.id} title={item.label} aria-label={item.label} aria-pressed={item.selected}
            onClick={() => {
              session.changePreferences({ emojiTone: item.id })
              setTones(false)
            }}>{item.glyph}</button>
        )) : panel.categories.map(item => (
          <button type="button" key={item.id} title={item.label} aria-label={item.label} aria-pressed={item.selected}
            onClick={() => chooseCategory(item.id)}>{item.icon}</button>
        ))}
      </div>}
      {(!small || !panel.categories.length || tones) && <h3 className="text-sm font-semibold">{panel.heading}</h3>}
      <div ref={grid} {...tap} className="emoji-grid" data-vaul-no-drag="" onPointerLeave={() => setHint("")}
        onClick={event => {
          const base = event.target instanceof HTMLButtonElement && event.target.dataset.base
          if (base) pick(base, event.shiftKey && !small)
        }}>
        {tiles}
        {!panel.items.length && <p className="col-span-full py-4 text-center text-sm text-muted-foreground">{panel.empty}</p>}
      </div>
      {!small && <div className="shrink-0 truncate border-t pt-2 text-sm text-muted-foreground">{hint || "Shift-click to add more than one emoji"}</div>}
    </div>
  )
  if (small) return (
    <>
      {button}
      <Drawer open={open} onOpenChange={setOpen} repositionInputs={false}>
        <DrawerContent data-panel="emoji" aria-describedby={undefined} onCloseAutoFocus={resume}
          onOpenAutoFocus={event => {
            event.preventDefault()
            if (event.target instanceof HTMLElement) event.target.focus({ preventScroll: true })
          }}>
          <DrawerTitle className="sr-only">Choose emoji</DrawerTitle>
          {content}
        </DrawerContent>
      </Drawer>
    </>
  )
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverAnchor asChild>{button}</PopoverAnchor>
      <PopoverContent side="top" align="end" sideOffset={14} aria-label="Choose emoji"
        onPointerDownOutside={event => {
          if (event.target instanceof Node && trigger.current?.contains(event.target)) event.preventDefault()
        }}
        onOpenAutoFocus={event => { event.preventDefault(); search.current?.focus() }} onCloseAutoFocus={resume}>
        {content}
      </PopoverContent>
    </Popover>
  )
}
