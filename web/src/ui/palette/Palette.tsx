import {
  ALargeSmall,
  AtSign,
  Bell,
  BellOff,
  Hash,
  ImageIcon,
  MessageCircle,
  MessagesSquare,
  MousePointerClick,
  PanelLeft,
  Palette as PaletteIcon,
  Plus,
  Search,
  Server,
  Settings,
  SlidersHorizontal,
  Users,
} from "lucide-react"
import { useState } from "react"

import { actions, placesFor, type Action } from "@/core/presentation"
import type { Buffer, BufferId } from "@/protocol"

import { keys, Panel, useSession, useSessionState } from "../kit"
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList, CommandShortcut } from "../primitives"

type Props = {
  readonly open: boolean
  readonly onClose: () => void
  readonly onPick: (buffer: BufferId) => void
  readonly onSearch: (text: string) => void
  readonly onMentions: () => void
  readonly onAddNetwork: () => void
  readonly onAppearance: () => void
  readonly onSettings: (section: "chat" | "interface" | "notifications" | null) => void
  readonly onChannelSettings: (() => void) | null
  readonly docking: Docking | null
}

type Side = "channels" | "people"

type Docking = {
  readonly channels: boolean
  readonly people: boolean | null
  readonly toggle: (side: Side) => void
}

const kindIcons = { channel: Hash, query: MessageCircle, server: Server } as const satisfies Record<Buffer["kind"], typeof Hash>

export function Palette({ open, onClose, ...actions }: Props) {
  return (
    <Panel open={open} onClose={onClose} name="palette" title="Jump to a channel or an action" className="w-[min(36rem,calc(100vw-2rem))]">
      <PaletteBody onClose={onClose} {...actions} />
    </Panel>
  )
}

const icons: Record<string, typeof Hash> = {
  search: Search, history: Search, mentions: AtSign, modes: SlidersHorizontal, add: Plus,
  appearance: PaletteIcon, settings: Settings, notifications: Bell, status: MessagesSquare,
  size: ALargeSmall, muted: BellOff, network: MousePointerClick, icons: ImageIcon, channels: PanelLeft, people: Users,
}

function PaletteBody({ onPick, onSearch, onMentions, onAddNetwork, onAppearance, onSettings, onChannelSettings, onClose, docking }: Omit<Props, "open">) {
  const session = useSession()
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  const active = useSessionState((state) => state.active)
  const [query, setQuery] = useState("")

  const places = placesFor(buffers, networks, active, query)
  const byValue = new Map(places.map((place) => [place.value, place.buffer.id]))
  const choices = actions(query, onChannelSettings !== null, docking)
  const select = {
    SearchFor: () => onSearch(query.trim()),
    Search: () => onSearch(""),
    Mentions: onMentions,
    Modes: () => onChannelSettings?.(),
    Add: onAddNetwork,
    Themes: onAppearance,
    Settings: () => onSettings(null),
    Notifications: () => onSettings("notifications"),
    Chat: () => onSettings("chat"),
    Interface: () => onSettings("interface"),
    Channels: () => { docking?.toggle("channels"); onClose() },
    People: () => { docking?.toggle("people"); onClose() },
  } satisfies Record<Action["target"], () => void>

  return (
    <Command
      shouldFilter={false}
      loop
      className="rounded-none bg-transparent"
      onValueChange={(value) => {
        const target = byValue.get(value.toLowerCase())
        if (target !== undefined) {
          session.warm(target)
        }
      }}
    >
      <CommandInput value={query} onValueChange={setQuery} placeholder="Jump to a channel, or type what to do" aria-label="Jump to a channel or an action" />
      <CommandList className="max-h-[min(26rem,60dvh)]">
        <CommandEmpty>Nothing here has that name.</CommandEmpty>
        {places.length > 0 && (
          <CommandGroup heading="Go to">
            {places.map(({ buffer, network, title, value }) => {
              const Icon = kindIcons[buffer.kind]
              return (
                <CommandItem key={buffer.id} value={value} onSelect={() => onPick(buffer.id)}>
                  <Icon aria-hidden />
                  <span className="truncate">{title}</span>
                  <span className="truncate text-xs text-muted-foreground">{network}</span>
                  <span className="ml-auto flex shrink-0 items-center gap-2 text-xs">
                    {buffer.muted && <BellOff aria-label="Muted" />}
                    {!buffer.muted && buffer.mentions > 0 && <span className="badge badge-mention">{buffer.mentions}</span>}
                    {!buffer.muted && buffer.mentions === 0 && buffer.unread > 0 && <span className="badge">{buffer.unread > 999 ? "999+" : buffer.unread}</span>}
                  </span>
                </CommandItem>
              )
            })}
          </CommandGroup>
        )}
        <CommandGroup heading="Do">
          {choices.map(({ key, target, title, shortcut }) => {
            const Icon = icons[key] ?? Settings
            return (
              <CommandItem key={key} value={key} onSelect={select[target]}>
                <Icon aria-hidden />
                <span className="truncate">{title}</span>
                {shortcut && <CommandShortcut>{keys(shortcut)}</CommandShortcut>}
              </CommandItem>
            )
          })}
        </CommandGroup>
      </CommandList>
    </Command>
  )
}
