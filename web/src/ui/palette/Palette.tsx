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

import type { Buffer, BufferId } from "@/protocol"

import { keys, Panel, placeName, useSession, useSessionState } from "../kit"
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

function urgency(buffer: Buffer): number {
  if (buffer.muted) {
    return 0
  }
  return buffer.mentions > 0 ? 2 : buffer.unread > 0 ? 1 : 0
}

function PaletteBody({ onPick, onSearch, onMentions, onAddNetwork, onAppearance, onSettings, onChannelSettings, onClose, docking }: Omit<Props, "open">) {
  const session = useSession()
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  const active = useSessionState((state) => state.active)
  const [query, setQuery] = useState("")

  const networkNames = new Map(networks.map((network) => [network.id, network.name]))
  const places = buffers
    .filter((buffer) => buffer.id !== active && !buffer.closed)
    .map((buffer) => ({ buffer, network: networkNames.get(buffer.network) ?? "", value: `${buffer.name} ${networkNames.get(buffer.network) ?? ""} ${buffer.id}` }))
    .sort((a, b) => urgency(b.buffer) - urgency(a.buffer))
  const byValue = new Map(places.map((place) => [place.value.toLowerCase(), place.buffer.id]))
  const wanted = query.trim()

  return (
    <Command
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
            {places.map(({ buffer, network, value }) => {
              const Icon = kindIcons[buffer.kind]
              return (
                <CommandItem key={buffer.id} value={value} onSelect={() => onPick(buffer.id)}>
                  <Icon aria-hidden />
                  <span className="truncate">{placeName(buffer, networks)}</span>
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
          {wanted !== "" && (
            <CommandItem forceMount value={`search history for ${wanted}`} onSelect={() => onSearch(wanted)}>
              <Search aria-hidden />
              <span className="truncate">Search history for "{wanted}"</span>
            </CommandItem>
          )}
          <CommandItem value="search history" onSelect={() => onSearch("")}>
            <Search aria-hidden />
            Search history
            <CommandShortcut>{keys("F")}</CommandShortcut>
          </CommandItem>
          <CommandItem value="mentions of you" onSelect={onMentions}>
            <AtSign aria-hidden />
            Show mentions of you
          </CommandItem>
          {onChannelSettings !== null && (
            <CommandItem value="channel settings modes topic key limit bans quiets invite only moderated" onSelect={onChannelSettings}>
              <SlidersHorizontal aria-hidden />
              Channel settings
            </CommandItem>
          )}
          <CommandItem value="add a network tracker" onSelect={onAddNetwork}>
            <Plus aria-hidden />
            Add a network
          </CommandItem>
          <CommandItem value="appearance theme colours light dark" onSelect={onAppearance}>
            <PaletteIcon aria-hidden />
            Change the theme
          </CommandItem>
          <CommandItem value="settings preferences options" onSelect={() => onSettings(null)}>
            <Settings aria-hidden />
            Settings
            <CommandShortcut>{keys(",")}</CommandShortcut>
          </CommandItem>
          <CommandItem value="notifications what pings you words highlights phone push alerts" onSelect={() => onSettings("notifications")}>
            <Bell aria-hidden />
            Notifications and what pings you
          </CommandItem>
          <CommandItem value="joins leaves quits status messages hide" onSelect={() => onSettings("chat")}>
            <MessagesSquare aria-hidden />
            Show or hide joins and leaves
          </CommandItem>
          <CommandItem value="text size font bigger smaller larger zoom" onSelect={() => onSettings("interface")}>
            <ALargeSmall aria-hidden />
            Change the text size
          </CommandItem>
          <CommandItem value="muted networks gather end hide group" onSelect={() => onSettings("interface")}>
            <BellOff aria-hidden />
            Choose where muted networks go
          </CommandItem>
          <CommandItem value="network name click collapse fold server messages" onSelect={() => onSettings("interface")}>
            <MousePointerClick aria-hidden />
            Choose what clicking a network’s name does
          </CommandItem>
          <CommandItem value="network icons favicons website logos names only" onSelect={() => onSettings("interface")}>
            <ImageIcon aria-hidden />
            Show or hide network icons
          </CommandItem>
          {docking !== null && (
            <CommandItem
              value={`${docking.channels ? "hide" : "show"} the channel list sidebar networks panel`}
              onSelect={() => {
                docking.toggle("channels")
                onClose()
              }}
            >
              <PanelLeft aria-hidden />
              {docking.channels ? "Hide the channel list" : "Show the channel list"}
            </CommandItem>
          )}
          {docking !== null && docking.people !== null && (
            <CommandItem
              value={`${docking.people ? "hide" : "show"} the people list members nicks users panel`}
              onSelect={() => {
                docking.toggle("people")
                onClose()
              }}
            >
              <Users aria-hidden />
              {docking.people ? "Hide the people list" : "Show the people list"}
            </CommandItem>
          )}
        </CommandGroup>
      </CommandList>
    </Command>
  )
}
