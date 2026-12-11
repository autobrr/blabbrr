import {
  ArrowDown,
  ArrowUp,
  AtSign,
  Bell,
  BellOff,
  CheckCheck,
  ChevronDown,
  ChevronsDownUp,
  ChevronsUpDown,
  CornerDownRight,
  Eye,
  EyeOff,
  GripVertical,
  LogOut,
  Palette,
  Pencil,
  Plug,
  Plus,
  Search,
  Settings,
  SlidersHorizontal,
  SquareTerminal,
  Trash2,
  Unplug,
} from "lucide-react"
import { useId, type ReactNode } from "react"

import type { Buffer, BufferId, NetworkId, NetworkStatus } from "@/protocol"

import { ActionMenu, ActionMenuButton, IconAction, keys, useSession, useSessionState, type Action, type Actions } from "../kit"
import { useNetworkSwitch } from "../networks"
import { choiceFor, previewsShown } from "../previews"
import { toast } from "../primitives"
import { SortableItem, SortableList, stepped, type Grip } from "../sortable"
import { useFolds, useMutedOpen } from "./folds"
import { groupNetworks, keptInSight, placed } from "./groups"
import { NetworkMark } from "./NetworkMark"

type Props = {
  readonly onPick: (buffer: BufferId) => void
  readonly onJump: () => void
  readonly onSearch: () => void
  readonly onMentions: () => void
  readonly onAddNetwork: () => void
  readonly onEditNetwork: (network: NetworkId) => void
  readonly onRemoveNetwork: (network: NetworkId) => void
  readonly onChannelSettings: (buffer: BufferId) => void
  readonly onAppearance: () => void
  readonly onSettings: () => void
}

const phaseLabels = {
  connecting: "Connecting",
  authenticating: "Signing in",
  joining: "Joining channels",
  ready: "",
  waiting: "Reconnecting",
  stopped: "Off",
} as const satisfies Record<NetworkStatus["phase"], string>

const waiting = (buffer: Buffer) => !buffer.muted && (buffer.mentions > 0 || buffer.unread > 0)

const behind = (buffer: Buffer) => buffer.mentions > 0 || buffer.unread > 0

export function Sidebar({ onPick, onJump, onSearch, onMentions, onAddNetwork, onEditNetwork, onRemoveNetwork, onChannelSettings, onAppearance, onSettings }: Props) {
  const session = useSession()
  const networks = useSessionState((state) => state.networks)
  const buffers = useSessionState((state) => state.buffers)
  const active = useSessionState((state) => state.active)
  const mentions = buffers.reduce((total, buffer) => total + (buffer.muted ? 0 : buffer.mentions), 0)
  const { folded, setFolded } = useFolds()
  const folding = useSessionState((state) => state.preferences.networkClick) === "fold"
  const marked = useSessionState((state) => state.preferences.networkIcons)
  const gather = useSessionState((state) => state.preferences.gatherMuted)
  const linkPreviews = useSessionState((state) => state.preferences.linkPreviews)
  const { open: mutedOpen, setOpen: setMutedOpen } = useMutedOpen()
  const listId = useId()
  const { following, quiet } = groupNetworks(networks, gather)
  const holdsActive = (network: NetworkStatus) => buffers.some((buffer) => buffer.id === active && buffer.network === network.id)
  const allIds = networks.map((network) => network.id)
  const followingIds = following.map((network) => network.id)
  const quietIds = quiet.map((network) => network.id)
  const nameOf = (id: NetworkId) => networks.find((network) => network.id === id)?.name ?? "That network"
  const reorder = (group: readonly NetworkId[]) => session.orderNetworks(placed(allIds, group))
  const steps = (group: readonly NetworkId[], id: NetworkId) => {
    const up = stepped(group, id, -1)
    const down = stepped(group, id, 1)
    return { up: up === null ? null : () => reorder(up), down: down === null ? null : () => reorder(down) }
  }

  const tucked = (shut: boolean, buffer: Buffer) => shut && buffer.id !== active && !waiting(buffer)
  const leave = (buffer: Buffer) => {
    session.command(buffer.id, "/part").catch((error: unknown) => {
      toast.error(error instanceof Error ? error.message : `${buffer.name} was not left.`)
    })
  }
  const previewAction = (buffer: Buffer): Action => {
    const shown = previewsShown({ linkPreviews }, buffer)
    return {
      label: shown ? "Hide link previews" : "Show link previews",
      icon: shown ? EyeOff : Eye,
      run: () => {
        session.choosePreviews(buffer.id, choiceFor({ linkPreviews }, buffer, !shown))
        toast(shown ? `Links in ${buffer.name} stay plain now` : `Links in ${buffer.name} show a preview now`)
      },
    }
  }
  const roomActions = (buffer: Buffer, network: NetworkStatus): Actions => [
    [
      ...(behind(buffer) ? [{ label: "Mark as read", icon: CheckCheck, run: () => session.markRead(buffer.id) }] : []),
      network.muted
        ? { label: `Unmute ${network.name}`, icon: Bell, run: () => session.mute({ network: network.id }, false) }
        : buffer.muted
          ? { label: `Unmute ${buffer.name}`, icon: Bell, run: () => session.mute({ buffer: buffer.id }, false) }
          : { label: `Mute ${buffer.name}`, icon: BellOff, run: () => session.mute({ buffer: buffer.id }, true) },
      ...(buffer.kind === "server" ? [] : [previewAction(buffer)]),
    ],
    buffer.kind === "channel" && !buffer.closed ? [{ label: "Channel settings", icon: SlidersHorizontal, opensDialog: true, run: () => onChannelSettings(buffer.id) }] : [],
    buffer.kind === "channel" ? [{ label: `Leave ${buffer.name}`, icon: LogOut, destructive: true, run: () => leave(buffer) }] : [],
  ]
  const room = (shut: boolean, network: NetworkStatus) => (buffer: Buffer) => (
    <li key={buffer.id} className="tuck-row" data-tucked={tucked(shut, buffer) ? "" : undefined} inert={tucked(shut, buffer)}>
      <div className="tuck">
        <ActionMenu actions={roomActions(buffer, network)}>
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
            {buffer.muted && <BellOff size={13} aria-label="Muted" />}
            {!buffer.muted && buffer.mentions > 0 && (
              <span className="badge badge-mention" aria-label={`${buffer.mentions} mentions`}>
                {buffer.mentions}
              </span>
            )}
            {!buffer.muted && buffer.mentions === 0 && buffer.unread > 0 && (
              <span className="badge" aria-label={`${buffer.unread} unread`}>
                {buffer.unread > 999 ? "999+" : buffer.unread}
              </span>
            )}
          </button>
        </ActionMenu>
      </div>
    </li>
  )

  const networkSection = (network: NetworkStatus, grip: Grip, group: readonly NetworkId[]) => {
    const own = buffers.filter((buffer) => buffer.network === network.id && !buffer.closed)
    const server = own.find((buffer) => buffer.kind === "server")
    const channels = own.filter((buffer) => buffer.kind === "channel")
    const queries = own.filter((buffer) => buffer.kind === "query")
    const label = phaseLabels[network.phase]
    const shut = folded.has(network.id)
    const privateTucked = queries.every((buffer) => tucked(shut, buffer))
    return (
      <section key={network.id} className="network">
        <NetworkRow
          network={network}
          server={server}
          shut={shut}
          unread={own.some(behind)}
          onFold={(fold) => setFolded(network.id, fold)}
          onMarkAllRead={() => own.filter(behind).forEach((buffer) => session.markRead(buffer.id))}
          onEdit={() => onEditNetwork(network.id)}
          onRemove={() => onRemoveNetwork(network.id)}
          onPick={onPick}
          grip={grip}
          moves={steps(group, network.id)}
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
        {network.phase === "waiting" && network.detail !== undefined && <p className="network-detail">{network.detail}</p>}
        <div className="network-rooms" id={`${listId}-${network.id}`}>
          {channels.length > 0 && <ul>{channels.map(room(shut, network))}</ul>}
          {queries.length > 0 && (
            <>
              <div className="tuck-row" data-tucked={privateTucked ? "" : undefined}>
                <div className="tuck">
                  <p className="list-label">Private</p>
                </div>
              </div>
              <ul>{queries.map(room(shut, network))}</ul>
            </>
          )}
        </div>
      </section>
    )
  }

  return (
    <nav className="sidebar" aria-label="Networks and channels">
      <p className="brand">blabbrr</p>
      <div className="sidebar-tools">
        <button type="button" className="tool" onClick={onJump}>
          <CornerDownRight size={15} aria-hidden />
          <span>Jump to</span>
          <kbd>{keys("K")}</kbd>
        </button>
        <button type="button" className="tool" onClick={onSearch}>
          <Search size={15} aria-hidden />
          <span>Search history</span>
          <kbd>{keys("F")}</kbd>
        </button>
        <button type="button" className="tool" onClick={onMentions}>
          <AtSign size={15} aria-hidden />
          <span>Mentions</span>
          {mentions > 0 && <span className="badge badge-mention">{mentions}</span>}
        </button>
      </div>
      <div className="sidebar-scroll">
        <SortableList items={followingIds} name={nameOf} onMove={reorder}>
          {following.map((network) => (
            <SortableItem key={network.id} id={network.id} className="network-slot">
              {(grip) => networkSection(network, grip, followingIds)}
            </SortableItem>
          ))}
        </SortableList>
        {quiet.length > 0 && (
          <section className="muted-group" aria-label="Muted networks">
            <button type="button" className="muted-head" aria-expanded={mutedOpen} aria-controls={`${listId}-muted`} onClick={() => setMutedOpen(!mutedOpen)}>
              <ChevronDown className="network-chevron" data-state={mutedOpen ? "open" : "closed"} aria-hidden />
              <BellOff size={13} aria-hidden />
              <span>Muted</span>
              <span className="muted-count">{quiet.length}</span>
            </button>
            <div className="muted-networks" id={`${listId}-muted`}>
              <SortableList items={quietIds} name={nameOf} onMove={reorder}>
                {quiet.map((network) => {
                  const shown = keptInSight(network, mutedOpen, holdsActive, active)
                  return (
                    <SortableItem key={network.id} id={network.id} className="tuck-row network-slot" data-tucked={shown ? undefined : ""} inert={!shown}>
                      {(grip) => <div className="tuck">{networkSection(network, grip, quietIds)}</div>}
                    </SortableItem>
                  )
                })}
              </SortableList>
            </div>
          </section>
        )}
      </div>
      <div className="sidebar-foot">
        <button type="button" className="tool add-network" onClick={onAddNetwork}>
          <Plus size={15} aria-hidden />
          <span>Add a network</span>
        </button>
        <IconAction label="Change the theme" onClick={onAppearance}>
          <Palette aria-hidden />
        </IconAction>
        <IconAction label="Settings" keys={keys(",")} onClick={onSettings}>
          <Settings aria-hidden />
        </IconAction>
      </div>
    </nav>
  )
}

type NetworkRowProps = {
  readonly network: NetworkStatus
  readonly server: Buffer | undefined
  readonly shut: boolean
  readonly unread: boolean
  readonly onFold: (fold: boolean) => void
  readonly onMarkAllRead: () => void
  readonly onEdit: () => void
  readonly onRemove: () => void
  readonly onPick: (buffer: BufferId) => void
  readonly grip: Grip
  readonly moves: { readonly up: (() => void) | null; readonly down: (() => void) | null }
  readonly children: ReactNode
}

function NetworkRow({ network, server, shut, unread, onFold, onMarkAllRead, onEdit, onRemove, onPick, grip, moves, children }: NetworkRowProps) {
  const session = useSession()
  const { stopped, toggle } = useNetworkSwitch(network)
  const often: Action[] = [
    ...(server === undefined ? [] : [{ label: "Open server messages", icon: SquareTerminal, run: () => onPick(server.id) }]),
    shut ? { label: "Expand channels", icon: ChevronsUpDown, run: () => onFold(false) } : { label: "Collapse channels", icon: ChevronsDownUp, run: () => onFold(true) },
    ...(unread ? [{ label: "Mark all as read", icon: CheckCheck, run: onMarkAllRead }] : []),
    network.muted
      ? { label: `Unmute ${network.name}`, icon: Bell, run: () => session.mute({ network: network.id }, false) }
      : { label: `Mute ${network.name}`, icon: BellOff, run: () => session.mute({ network: network.id }, true) },
  ]
  const actions: Actions = [
    often,
    [...(moves.up === null ? [] : [{ label: "Move up", icon: ArrowUp, run: moves.up }]), ...(moves.down === null ? [] : [{ label: "Move down", icon: ArrowDown, run: moves.down }])],
    [
      { label: "Edit network", icon: Pencil, opensDialog: true, run: onEdit },
      { label: stopped ? "Connect" : "Disconnect", icon: stopped ? Plug : Unplug, run: toggle },
    ],
    [{ label: "Remove network", icon: Trash2, destructive: true, opensDialog: true, run: onRemove }],
  ]
  return (
    <ActionMenu actions={actions} holdOpens={false}>
      <div className="network-row" {...grip}>
        {children}
        <ActionMenuButton actions={actions} label={`${network.name} options`} className="network-menu" />
        <GripVertical className="network-grip" aria-hidden />
      </div>
    </ActionMenu>
  )
}
