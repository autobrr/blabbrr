import { BellOff } from "lucide-react"
import { useEffect, useLayoutEffect, useRef, useState } from "react"

import { canManageChats, jumpPlaceholder, jumpTitle, layout, paletteGroups, sidebarFor, toolLabels, trackerWording, type Action, type Docking, type SettingsSection } from "@/core/presentation"
import type { BufferId } from "@/protocol"

import { keys, NetworkMark, Panel, useSession, useSessionState } from "../kit"
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList, CommandShortcut, commandScore } from "../primitives"

import { paletteIcons } from "./icons"

type Props = {
  readonly open: boolean
  readonly onClose: () => void
  readonly onPick: (buffer: BufferId) => void
  readonly onSearch: (text: string) => void
  readonly onUnread: () => void
  readonly onQuiet: () => void
  readonly onManageChats: () => void
  readonly onShortcuts: () => void
  readonly onMentions: () => void
  readonly onAddNetwork: () => void
  readonly onAppearance: () => void
  readonly onSettings: (section: SettingsSection | null) => void
  readonly onChannelSettings: (() => void) | null
  readonly docking: (Docking & { toggle: (side: "channels" | "people") => void }) | null
}

export function Palette({ open, onClose, ...actions }: Props) {
  return (
    <Panel open={open} onClose={onClose} name="palette" title={jumpTitle}>
      <PaletteBody onClose={onClose} {...actions} />
    </Panel>
  )
}

function PaletteBody({ onPick, onSearch, onUnread, onShortcuts, onQuiet, onManageChats, onMentions, onAddNetwork, onAppearance, onSettings, onChannelSettings, onClose, docking }: Omit<Props, "open">) {
  const session = useSession()
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  const active = useSessionState((state) => state.active)
  const unreadBadges = useSessionState(state => state.preferences.unreadBadges)
  const marked = useSessionState((state) => state.preferences.networkIcons)
  const support = useSessionState((state) => state.support)
  const [query, setQuery] = useState("")

  const groups = paletteGroups(commandScore, buffers, networks, active, query, onChannelSettings !== null, docking, trackerWording, unreadBadges, canManageChats({ buffers, support }))
  const choices = groups.map((group) => group.items).flat()
  const [selected, setSelected] = useState("")
  const current = choices.find((choice) => choice.key === selected) ?? choices[0]
  const value = current?.key ?? ""
  if (value !== selected) setSelected(value)
  const room = current?.target === "Room" ? current.room : null
  useEffect(() => {
    if (room !== null) session.warm(room)
  }, [session, room])

  const command = useRef<HTMLDivElement>(null)
  const previous = useRef(value)
  useLayoutEffect(() => {
    if (previous.current !== value && !choices.some((choice) => choice.key === previous.current)) {
      command.current?.querySelector("[cmdk-list]")?.scrollTo(0, 0)
    }
    previous.current = value
  }, [choices, value])

  const select = {
    SearchFor: () => onSearch(query.trim()),
    Search: () => onSearch(""),
    Mentions: onMentions,
    Unread: onUnread,
    MarkAll: () => {
      const sidebar = sidebarFor(networks, buffers, active, session.getState().preferences.gatherMuted)
      session.markAllRead(sidebar.overview.unread)
      onClose()
    },
    Bookmarks: () => onSearch("is:bookmark"),
    Shortcuts: onShortcuts,
    Quiet: onQuiet,
    Chats: onManageChats,
    Modes: () => onChannelSettings?.(),
    Add: onAddNetwork,
    Themes: onAppearance,
    Channels: () => { docking?.toggle("channels"); onClose() },
    People: () => { docking?.toggle("people"); onClose() },
  } satisfies Record<Exclude<Action["target"], "Settings">, () => void>

  return (
    <Command
      ref={command}
      value={value}
      shouldFilter={false}
      loop
      className="rounded-none bg-transparent"
      onValueChange={setSelected}
    >
      <CommandInput value={query} onValueChange={setQuery} placeholder={jumpPlaceholder} aria-label={jumpTitle} />
      <CommandList style={{ maxHeight: `min(${String(layout.jumpMax)}rem, ${String(layout.jumpPercent)}dvh)` }}>
        <CommandEmpty>Nothing here has that name.</CommandEmpty>
        {groups.map(({ heading, items }) => (
          <CommandGroup key={heading} heading={heading}>
            {items.map((item) => {
              const Icon = paletteIcons[item.glyph]
              const mark = marked && item.target === "Room" ? networks.find((network) => network.id === item.network) : undefined
              const pick = () => {
                if (item.target === "Room") onPick(item.room)
                else if (item.target === "Settings") onSettings(item.section)
                else select[item.target]()
              }
              return (
                <CommandItem
                  key={item.key}
                  value={item.key}
                  onSelect={pick}
                  aria-description={item.target === "Room" && item.waiting && !item.badge ? toolLabels.unread : undefined}
                >
                  <Icon aria-hidden />
                  <span className={item.target === "Room" && item.waiting ? "truncate font-semibold" : "truncate"}>{item.title}</span>
                  {item.target === "Room" ? (
                    <>
                      {mark !== undefined && <NetworkMark network={mark} />}
                      <span className="truncate text-xs text-muted-foreground">{item.detail}</span>
                      <span className="ml-auto flex shrink-0 items-center gap-2 text-xs">
                        {item.muted && <BellOff aria-label="Muted" />}
                        {item.badge && <span className={item.badge.mention ? "badge badge-mention" : "badge"} aria-label={item.badge.title}>{item.badge.label}</span>}
                      </span>
                    </>
                  ) : item.shortcut && <CommandShortcut>{keys(item.shortcut)}</CommandShortcut>}
                </CommandItem>
              )
            })}
          </CommandGroup>
        ))}
      </CommandList>
    </Command>
  )
}
