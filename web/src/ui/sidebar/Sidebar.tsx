import { quietTitle, panelKeys, groupLabels, waiting, mentionCount, roomBadge, roomMenu, type RoomCommand, placed, sidebarFor, networkOrder, networkMenu, type NetworkCommand, type NetworkSection } from "@/core/presentation"
import {
  AtSign,
  BellOff,
  ChevronDown,
  CornerDownRight,
  GripVertical,
  Palette,
  Pin,
  Plus,
  Search,
  Settings,
  SquareTerminal,
} from "lucide-react"
import { useId, type ReactNode } from "react"

import type { Buffer, BufferId, NetworkId, NetworkStatus } from "@/protocol"

import { ActionMenu, ActionMenuButton, IconAction, keys, networkIcons, roomIcons, useSession, useSessionState, type Actions } from "../kit"
import { useNetworkSwitch } from "../networks"
import { toast } from "../primitives"
import { SortableItem, SortableList, type Grip } from "../sortable"
import { useFolds, useMutedOpen } from "./folds"
import { NetworkMark } from "./NetworkMark"

type Props = {
  readonly onPick: (buffer: BufferId) => void
  readonly onJump: () => void
  readonly onSearch: () => void
  readonly onMentions: () => void
  readonly onQuiet: (room: BufferId | null) => void
  readonly onConversation: (network: NetworkId, privateChat: boolean) => void
  readonly onAddNetwork: () => void
  readonly onEditNetwork: (network: NetworkId) => void
  readonly onRemoveNetwork: (network: NetworkId) => void
  readonly onChannelSettings: (buffer: BufferId) => void
  readonly onAppearance: () => void
  readonly onSettings: () => void
}

export function Sidebar({ onPick, onJump, onSearch, onMentions, onQuiet, onConversation, onAddNetwork, onEditNetwork, onRemoveNetwork, onChannelSettings, onAppearance, onSettings }: Props) {
  const session = useSession()
  const networks = useSessionState((state) => state.networks)
  const buffers = useSessionState((state) => state.buffers)
  const active = useSessionState((state) => state.active)
  const mentions = mentionCount(buffers)
  const { folded, setFolded } = useFolds()
  const folding = useSessionState((state) => state.preferences.networkClick) === "fold"
  const marked = useSessionState((state) => state.preferences.networkIcons)
  const quietMode = useSessionState((state) => !!state.preferences.doNotDisturbUntil)
  const gather = useSessionState((state) => state.preferences.gatherMuted)
  const linkPreviews = useSessionState((state) => state.preferences.linkPreviews)
  const { open: mutedOpen, setOpen: setMutedOpen } = useMutedOpen()
  const listId = useId()
  const { following, quiet } = sidebarFor(networks, buffers, active, gather)
  const allIds = networks.map((network) => network.id)
  const followingIds = following.map(({ network }) => network.id)
  const quietIds = quiet.map(({ network }) => network.id)
  const nameOf = (id: NetworkId) => networks.find((network) => network.id === id)?.name ?? "That network"
  const reorder = (group: readonly NetworkId[]) => session.orderNetworks(placed(allIds, group))
  const step = (id: NetworkId, over: NetworkId | undefined) => over === undefined ? null : () => {
    const order = networkOrder(networks, gather, id, over)
    if (order) session.orderNetworks(order)
  }

  const leave = (buffer: Buffer, command: "/part" | "/close") => {
    session.command(buffer.id, command).catch((error: unknown) => {
      toast.error(error instanceof Error ? error.message : `Could not close ${buffer.name}.`)
    })
  }
  const roomActions = (buffer: Buffer, network: NetworkStatus, peers: readonly Buffer[], index: number): Actions => {
    const { groups, mute, preview, pinned, up, down } = roomMenu(buffer, network, { linkPreviews }, peers, index)
    const toggleMute = () => session.mute(mute.target, mute.muted)
    const togglePreviews = () => {
      session.choosePreviews(buffer.id, preview.choice)
      toast(preview.notice)
    }
    const run: Record<RoomCommand, () => void> = {
      pause: () => onQuiet(buffer.id),
      pin: () => session.orderBuffer(buffer.id, true),
      unpin: () => session.orderBuffer(buffer.id, false),
      up: () => session.orderBuffer(buffer.id, pinned, up),
      down: () => session.orderBuffer(buffer.id, pinned, down),
      read: () => session.markRead(buffer.id),
      mute: toggleMute,
      unmute: toggleMute,
      show: togglePreviews,
      hide: togglePreviews,
      settings: () => onChannelSettings(buffer.id),
      leave: () => leave(buffer, "/part"),
      close: () => leave(buffer, "/close"),
    }
    return groups.map((group) => group.map(({ command, ...item }) => ({ ...item, icon: roomIcons[command], run: run[command] })))
  }
  const room = (shut: boolean, { network, pinned }: NetworkSection) => (buffer: Buffer, index: number, peers: readonly Buffer[]) => {
    const tucked = shut && !pinned.has(buffer.id)
    const badge = roomBadge(buffer)
    return (
      <li key={buffer.id} className="tuck-row" data-tucked={tucked ? "" : undefined} inert={tucked}>
        <div className="tuck">
          <ActionMenu actions={roomActions(buffer, network, peers, index)}>
            <button
              type="button"
              className="room"
              aria-current={buffer.id === active ? "page" : undefined}
              data-muted={buffer.muted ? "" : undefined}
              data-unread={buffer.unread > 0 && !buffer.muted ? "" : undefined}
              onPointerEnter={() => session.warm(buffer.id)}
              onFocus={() => session.warm(buffer.id)}
              onClick={() => onPick(buffer.id)}
            >
              <span className="room-name">{buffer.name}</span>
              {buffer.pinned && <Pin size={13} aria-label="Pinned" />}
              {buffer.muted && <BellOff size={13} aria-label="Muted" />}
              {badge && <span className={badge.mention ? "badge badge-mention" : "badge"} aria-label={badge.title}>{badge.label}</span>}
            </button>
          </ActionMenu>
        </div>
      </li>
    )
  }

  const networkSection = (section: NetworkSection, grip: Grip) => {
    const { network, server, channels, queries, label, pinned, unread } = section
    const shut = folded.has(network.id)
    const privateTucked = shut && queries.every((buffer) => !pinned.has(buffer.id))
    return (
      <section key={network.id} className="network">
        <NetworkRow
          section={section}
          shut={shut}
          onFold={(fold) => setFolded(network.id, fold)}
          onMarkAllRead={() => unread.forEach((id) => session.markRead(id))}
          onConversation={(privateChat) => onConversation(network.id, privateChat)}
          onEdit={() => onEditNetwork(network.id)}
          onRemove={() => onRemoveNetwork(network.id)}
          onPick={onPick}
          grip={grip}
          moves={{ up: step(network.id, section.up), down: step(network.id, section.down) }}
        >
          {folding ? (
            <>
              <button
                type="button"
                className="network-head"
                data-mode="fold"
                data-phase={network.phase}
                data-muted={network.muted ? "" : undefined}
                aria-expanded={!shut}
                aria-controls={`${listId}-${network.id}`}
                title={network.detail}
                onClick={() => setFolded(network.id, !shut)}
              >
                <ChevronDown className="network-chevron" data-state={shut ? "closed" : "open"} aria-hidden />
                {marked && <NetworkMark network={network} />}
                <span className="network-name">{network.name}</span>
                <span className="phase-dot" aria-hidden />
                {label !== "" && <span className="network-phase">{label}</span>}
                {network.muted && <BellOff size={13} className="network-muted" aria-label="Muted" />}
              </button>
              {server !== undefined && (
                <IconAction
                  label={`${network.name} server messages`}
                  size="icon-sm"
                  className="network-server pointer-fine:size-7"
                  aria-current={server.id === active ? "page" : undefined}
                  data-unread={waiting(server) ? "" : undefined}
                  onClick={() => onPick(server.id)}
                >
                  <SquareTerminal aria-hidden />
                </IconAction>
              )}
            </>
          ) : (
            <>
              <button
                type="button"
                className="network-fold"
                data-state={shut ? "closed" : "open"}
                aria-expanded={!shut}
                aria-controls={`${listId}-${network.id}`}
                aria-label={`${network.name} channels`}
                title={shut ? "Expand" : "Collapse"}
                onClick={() => setFolded(network.id, !shut)}
              >
                <ChevronDown aria-hidden />
              </button>
              <button
                type="button"
                className="network-head"
                data-phase={network.phase}
                data-muted={network.muted ? "" : undefined}
                aria-current={server !== undefined && server.id === active ? "page" : undefined}
                title={network.detail}
                disabled={server === undefined}
                onClick={() => server !== undefined && onPick(server.id)}
              >
                {marked && <NetworkMark network={network} />}
                <span className="network-name">{network.name}</span>
                <span className="phase-dot" aria-hidden />
                {label !== "" && <span className="network-phase">{label}</span>}
                {network.muted && <BellOff size={13} className="network-muted" aria-label="Muted" />}
              </button>
            </>
          )}
        </NetworkRow>
        {section.detail !== undefined && <p className="network-detail">{section.detail}</p>}
        <div className="network-rooms" id={`${listId}-${network.id}`}>
          {channels.length > 0 && <ul>{channels.map(room(shut, section))}</ul>}
          {queries.length > 0 && (
            <>
              <div className="tuck-row" data-tucked={privateTucked ? "" : undefined}>
                <div className="tuck">
                  <p className="list-label">{groupLabels.private}</p>
                </div>
              </div>
              <ul>{queries.map(room(shut, section))}</ul>
            </>
          )}
        </div>
      </section>
    )
  }

  return (
    <nav className="sidebar" aria-label={groupLabels.sidebar}>
      <p className="brand">blabbrr</p>
      <div className="sidebar-tools">
        <button type="button" className="tool" onClick={onJump}>
          <CornerDownRight size={15} aria-hidden />
          <span>Jump to</span>
          <kbd>{keys(panelKeys.jump)}</kbd>
        </button>
        <button type="button" className="tool" onClick={onSearch}>
          <Search size={15} aria-hidden />
          <span>Search history</span>
          <kbd>{keys(panelKeys.search)}</kbd>
        </button>
        <button type="button" className="tool" onClick={onMentions}>
          <AtSign size={15} aria-hidden />
          <span>Mentions</span>
          {mentions > 0 && <span className="badge badge-mention">{mentions}</span>}
        </button>
      </div>
      <div className="sidebar-scroll">
        <div className="network-groups">
          <SortableList items={followingIds} name={nameOf} onMove={reorder}>
            {following.map((section) => (
              <SortableItem key={section.network.id} id={section.network.id} className="network-slot">
                {(grip) => networkSection(section, grip)}
              </SortableItem>
            ))}
          </SortableList>
          {quiet.length > 0 && (
            <section className="muted-group" aria-label={groupLabels.muted}>
              <button type="button" className="muted-head" aria-expanded={mutedOpen} aria-controls={`${listId}-muted`} onClick={() => setMutedOpen(!mutedOpen)}>
                <ChevronDown className="network-chevron" data-state={mutedOpen ? "open" : "closed"} aria-hidden />
                <BellOff size={13} aria-hidden />
                <span>Muted</span>
                <span className="muted-count">{quiet.length}</span>
              </button>
              <div className="muted-networks" id={`${listId}-muted`}>
                <SortableList items={quietIds} name={nameOf} onMove={reorder}>
                  {quiet.map((section) => {
                    const shown = mutedOpen || section.holdsActive
                    return (
                      <SortableItem key={section.network.id} id={section.network.id} className="tuck-row network-slot" data-tucked={shown ? undefined : ""} inert={!shown}>
                        {(grip) => <div className="tuck">{networkSection(section, grip)}</div>}
                      </SortableItem>
                    )
                  })}
                </SortableList>
              </div>
            </section>
          )}
        </div>
      </div>
      {quietMode && (
        <button type="button" className="tool" onClick={() => onQuiet(null)}>
          <BellOff size={15} aria-hidden />
          <span>{quietTitle}</span>
        </button>
      )}
      <div className="sidebar-foot">
        <button type="button" className="tool add-network" onClick={onAddNetwork}>
          <Plus size={15} aria-hidden />
          <span>Add a network</span>
        </button>
        <IconAction label="Change the theme" onClick={onAppearance}>
          <Palette aria-hidden />
        </IconAction>
        <IconAction label="Settings" keys={keys(panelKeys.settings)} onClick={onSettings}>
          <Settings aria-hidden />
        </IconAction>
      </div>
    </nav>
  )
}

type NetworkRowProps = {
  readonly section: NetworkSection
  readonly shut: boolean
  readonly onFold: (fold: boolean) => void
  readonly onMarkAllRead: () => void
  readonly onConversation: (privateChat: boolean) => void
  readonly onEdit: () => void
  readonly onRemove: () => void
  readonly onPick: (buffer: BufferId) => void
  readonly grip: Grip
  readonly moves: { readonly up: (() => void) | null; readonly down: (() => void) | null }
  readonly children: ReactNode
}

function NetworkRow({ section, shut, onFold, onMarkAllRead, onConversation, onEdit, onRemove, onPick, grip, moves, children }: NetworkRowProps) {
  const session = useSession()
  const { network, server } = section
  const { toggle } = useNetworkSwitch(network)
  const run: Record<NetworkCommand, () => void> = {
    join: () => onConversation(false),
    chat: () => onConversation(true),
    server: () => { if (server) onPick(server.id) },
    expand: () => onFold(false),
    collapse: () => onFold(true),
    read: onMarkAllRead,
    mute: () => session.mute({ network: network.id }, true),
    unmute: () => session.mute({ network: network.id }, false),
    up: () => moves.up?.(),
    down: () => moves.down?.(),
    edit: onEdit,
    connect: toggle,
    disconnect: toggle,
    remove: onRemove,
  }
  const actions: Actions = networkMenu(section, shut).map((group) =>
    group.map(({ command, ...item }) => ({ ...item, icon: networkIcons[command], run: run[command] })),
  )
  return (
    <ActionMenu actions={actions} holdOpens={false}>
      <div className="network-row" {...grip}>
        {children}
        {server && (
          <IconAction label={`Join a channel on ${network.name}`} size="icon-sm" className="network-join pointer-fine:size-7" onClick={run.join}>
            <Plus aria-hidden />
          </IconAction>
        )}
        <ActionMenuButton actions={actions} label={`${network.name} options`} className="network-menu" />
        <GripVertical className="network-grip" aria-hidden />
      </div>
    </ActionMenu>
  )
}
