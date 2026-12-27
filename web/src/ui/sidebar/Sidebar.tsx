import { arrangeLabels, canArrange, canManageChats, conversationDrop, dropTargets, networkList, closePrivateChat, closeSwipe, quietTitle, panelKeys, groupLabels, mentionCount, roomActivity, roomLists, roomMenu, roomMoves, roomNeighbors, type RoomCommand, placed, networkOrder, directMenu, networkMenu, type NetworkCommand, type NetworkSection, toolLabels } from "@/core/presentation"
import {
  ArrowUpDown,
  AtSign,
  BellOff,
  Check,
  ChevronDown,
  CornerDownRight,
  GripVertical,
  Palette,
  Plus,
  Search,
  Settings,
  MessageSquare,
} from "lucide-react"
import { memo, useId, useState, type ReactNode } from "react"

import type { Buffer, BufferId, NetworkId, NetworkStatus, Preferences } from "@/protocol"

import { ActionMenu, ActionMenuButton, CertificateNotice, IconAction, keys, NetworkMark, networkIcons, roomIcons, useSession, useSessionState, type Actions } from "../kit"
import { useNetworkSwitch } from "../networks"
import { toast } from "../primitives"
import { SortableArea, SortableItem, SortableList, useDragRow, useLifted, type Grip, type RowDrag } from "../sortable"
import { PhoneOverview, type OverviewSearch } from "./PhoneOverview"
import { useSidebar } from "./context"
import { readCollapsed, sectionFolds, useFolds, useMutedOpen } from "./folds"
import { useRowFocus } from "./rowFocus"
import { swipeToReveal } from "./swipe"

type Props = {
  readonly overviewSearch?: OverviewSearch | undefined
  readonly onPick: (buffer: BufferId) => void
  readonly onLeave: (buffer: Buffer, command: "/part" | "/close") => void
  readonly onJump: () => void
  readonly onSearch: () => void
  readonly onMentions: () => void
  readonly onQuiet: (room: BufferId | null) => void
  readonly onConversation: (network: NetworkId, privateChat: boolean) => void
  readonly onAddNetwork: () => void
  readonly onEditNetwork: (network: NetworkId) => void
  readonly onRemoveNetwork: (network: NetworkId) => void
  readonly onResetOrder: (channelsOf: NetworkId | null) => void
  readonly onManageChats: () => void
  readonly onChannelSettings: (buffer: BufferId) => void
  readonly onDelete: (buffer: BufferId) => void
  readonly onAppearance: () => void
  readonly onSettings: () => void
}

export function Sidebar({ overviewSearch, onPick, onLeave, onJump, onSearch, onMentions, onQuiet, onConversation, onAddNetwork, onEditNetwork, onRemoveNetwork, onResetOrder, onManageChats, onChannelSettings, onDelete, onAppearance, onSettings }: Props) {
  const session = useSession()
  const { networks, buffers, active, gather, unreadBadges, groups } = useSidebar()
  const mentions = mentionCount(buffers)
  const { folded, setFolded } = useFolds()
  const folding = useSessionState((state) => state.preferences.networkClick) === "fold"
  const marked = useSessionState((state) => state.preferences.networkIcons)
  const quietMode = useSessionState((state) => !!state.preferences.doNotDisturbUntil)
  const linkPreviews = useSessionState((state) => state.preferences.linkPreviews)
  const support = useSessionState((state) => state.support)
  const mentionControls = support["mention-controls"]
  const canReset = support["conversation-reset"]
  const { open: mutedOpen, setOpen: setMutedOpen } = useMutedOpen()
  const listId = useId()
  const { pinned, direct, following, quiet, pinnedBadge, directBadge, networksBadge, overview } = groups
  const allIds = networks.map((network) => network.id)
  const followingIds = following.map(({ network }) => network.id)
  const quietIds = quiet.map(({ network }) => network.id)
  const nameOf = (id: NetworkId) => networks.find((network) => network.id === id)?.name ?? "That network"
  const reorder = (group: readonly NetworkId[]) => session.orderNetworks(placed(allIds, group))
  const step = (id: NetworkId, over: NetworkId | undefined) => over === undefined ? null : () => {
    const order = networkOrder(networks, gather, id, over)
    if (order) session.orderNetworks(order)
  }

  const inTabs = !!overviewSearch
  const movable = canArrange({ support })
  const [arranging, setArranging] = useState(false)
  const editing = movable && arranging
  const rows: RowDrag = {
    name: (id) => buffers.find((buffer) => buffer.id === id)?.name ?? "That conversation",
    targets: (id) => dropTargets(session.getState(), readCollapsed(inTabs), id),
    drop: (id, list, index) => conversationDrop(session.getState(), readCollapsed(inTabs), id, list, index),
    onDrop: (id, { move, refusal }) => {
      if (move) session.dropConversation(id, move)
      else if (refusal) toast(refusal)
    },
  }
  const editButton = movable && buffers.some((buffer) => !buffer.closed && buffer.kind !== "server") && (
    <button type="button" className="tool edit-sidebar" aria-label={editing ? arrangeLabels.done : arrangeLabels.edit} onClick={() => setArranging(!editing)}>
      {editing ? <Check size={16} aria-hidden /> : <ArrowUpDown size={16} aria-hidden />}
      <span>{editing ? arrangeLabels.done : arrangeLabels.edit}</span>
    </button>
  )
  const emptyList = (name: "pinned" | "direct", entries: typeof pinned, sources: typeof pinned) => {
    const accepts = (id: BufferId) => rows.targets(id).some(({ list }) => list === name)
    return movable && entries.length === 0 &&
      <EmptyList name={name} editing={editing && sources.some(({ buffer }) => accepts(buffer.id))} accepts={accepts} inTabs={inTabs} />
  }
  const manages = canManageChats({ buffers, support })
  const emptied = (name: "pinned" | "direct", entries: typeof pinned) =>
    movable && entries.length === 1 && !(name === "direct" && manages) ? editing ? "hint" : "gone" : undefined
  const inNetworks = [...following, ...quiet].flatMap((section) => section.rooms)
  const neighbors = roomNeighbors(roomLists({ networks, buffers, active, preferences: { gatherMuted: gather }, support }, { overview: inTabs, networks: [...folded] }, groups))

  const room = ({ buffer, network }: NetworkSection["rooms"][number], grouped: boolean, tucked = false) => (
    <Room
      key={buffer.id}
      buffer={buffer}
      network={network}
      grouped={grouped}
      unreadBadges={unreadBadges}
      tucked={tucked}
      active={buffer.id === active}
      linkPreviews={linkPreviews}
      mentionControls={mentionControls}
      up={neighbors.get(buffer.id)?.up}
      down={neighbors.get(buffer.id)?.down}
      inTabs={inTabs}
      movable={movable}
      editing={editing}
      onPick={onPick}
      onLeave={onLeave}
      onQuiet={onQuiet}
      onChannelSettings={onChannelSettings}
      onDelete={onDelete}
    />
  )

  const networkSection = (section: NetworkSection, grip: Grip) => {
    const { network, server, dot, tooltip, unread } = section
    const rooms = overviewSearch ? section.rooms.filter(entry => entry.buffer.kind === "channel") : section.rooms
    const shut = folded.has(network.id)

    return (
      <section key={network.id} className="network" data-slide="" data-drop-list={networkList(network.id)} data-closed={shut ? "" : undefined}>
        <NetworkRow
          section={section}
          shut={shut}
          mentionControls={mentionControls}
          canReset={canReset}
          onFold={(fold) => setFolded(network.id, fold)}
          onMarkAllRead={() => unread.forEach((id) => session.markRead(id))}
          onConversation={(privateChat) => onConversation(network.id, privateChat)}
          onEdit={() => onEditNetwork(network.id)}
          onRemove={() => onRemoveNetwork(network.id)}
          onManageChats={onManageChats}
          onReset={() => onResetOrder(network.id)}
          onPick={onPick}
          grip={grip}
          moves={{ up: step(network.id, section.up), down: step(network.id, section.down) }}
        >
          {!folding && (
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
          )}
          <button
            type="button"
            className="network-head"
            data-mode={folding ? "fold" : undefined}
            data-phase={network.phase}
            data-muted={network.muted ? "" : undefined}
            aria-expanded={folding ? !shut : undefined}
            aria-controls={folding ? `${listId}-${network.id}` : undefined}
            aria-current={server?.id === active ? "page" : undefined}
            title={tooltip}
            disabled={!folding && !server}
            onClick={() => {
              if (folding) setFolded(network.id, !shut)
              else if (server) onPick(server.id)
            }}
          >
            {folding && <ChevronDown className="network-chevron" data-state={shut ? "closed" : "open"} aria-hidden />}
            {marked && <NetworkMark network={network} />}
            <span className="network-name">{network.name}</span>
            <span className="phase-dot" data-dot={dot} aria-hidden />
            {network.muted && <BellOff size={13} className="network-muted" aria-label="Muted" />}
            <Badge value={section.serverBadge} />
          </button>
        </NetworkRow>
        {section.detail !== undefined && <p className="network-detail" data-slide="">
          {section.trust ? <CertificateNotice text={section.detail} /> : section.detail}
          {section.trust && <button type="button" className="block text-sidebar-foreground underline underline-offset-2" onClick={() => onEditNetwork(network.id)}>{section.trust}</button>}
        </p>}
        <div className="network-rooms" id={`${listId}-${network.id}`}>
          {rooms.length > 0 && <ul>{rooms.map(entry => room(entry, false, shut && !entry.visibleWhenFolded))}</ul>}
        </div>
      </section>
    )
  }

  const sections = (
    <>
      {following.length > 0 && (
        <SidebarGroup name="following" badge={networksBadge}>
          <div className="following-networks">
            <SortableList items={followingIds} name={nameOf} onMove={reorder}>
              {following.map((section) => (
                <SortableItem key={section.network.id} id={section.network.id} className="network-slot">
                  {(grip) => networkSection(section, grip)}
                </SortableItem>
              ))}
            </SortableList>
          </div>
        </SidebarGroup>
      )}
      {quiet.length > 0 && (
        <section className="muted-group" aria-label={groupLabels.muted}>
          <button type="button" className="muted-head" data-slide="" aria-expanded={mutedOpen} aria-controls={`${listId}-muted`} onClick={() => setMutedOpen(!mutedOpen)}>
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
    </>
  )
  const directActions: Actions = directMenu(overview.directRooms.length, canReset, manages).map((group) =>
    group.map(({ command, ...item }) => ({ ...item, icon: networkIcons[command], run: command === "manage" ? onManageChats : () => onResetOrder(null) })))
  const directHead = (label: ReactNode) => directActions.length === 0 ? label : (
    <ActionMenu actions={directActions}>
      <div className="direct-row" data-slide="">
        {label}
        <ActionMenuButton actions={directActions} label={`${groupLabels.direct} options`} className="direct-options" waitForTap edgeGap={8} />
      </div>
    </ActionMenu>
  )
  const quietAction = quietMode && (
    <button type="button" className="tool" onClick={() => onQuiet(null)}>
      <BellOff size={15} aria-hidden />
      <span>{quietTitle}</span>
    </button>
  )

  if (overviewSearch) {
    const list = (entries: typeof pinned, name: "pinned" | "direct", head = (label: ReactNode) => label, shown = entries.length > 0) => shown && (
      <section className="sidebar-group" data-group={name} data-drop-list={name} data-emptied={emptied(name, entries)} aria-label={groupLabels[name]}>
        {head(<h2 className="list-label" data-slide="">{groupLabels[name]}</h2>)}
        {emptied(name, entries) === "hint" && <p className="left-hint" aria-hidden>{emptyHints[name]}</p>}
        {entries.length > 0 && <ul>{entries.map(entry => room(entry, true))}</ul>}
      </section>
    )
    return (
      <PhoneOverview
        key={active}
        current={buffers.find(entry => entry.id === active) ?? null}
        overview={overview}
        onJump={onJump}
        search={overviewSearch}
        onAddNetwork={onAddNetwork}
        onAppearance={onAppearance}
        onSettings={onSettings}
        quietAction={quietAction}
        editButton={editButton}
        rows={rows}
        channels={<>{emptyList("pinned", overview.channelPins, inNetworks.filter(({ buffer }) => buffer.kind === "channel"))}{list(overview.channelPins, "pinned")}{sections}</>}
        direct={
          <>
            {emptyList("pinned", overview.directPins, overview.directRooms)}
            {list(overview.directPins, "pinned")}
            {directActions.length === 0 && emptyList("direct", overview.directRooms, overview.directPins)}
            {list(overview.directRooms, "direct", directHead, overview.directRooms.length > 0 || directActions.length > 0)}
            {!overview.directPins.length && !overview.directRooms.length && <p className="empty-direct">{toolLabels.emptyDirect}</p>}
          </>
        }
      />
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
          <span>{toolLabels.search}</span>
          <kbd>{keys(panelKeys.search)}</kbd>
        </button>
        <button type="button" className="tool" onClick={onMentions}>
          <AtSign size={15} aria-hidden />
          <span>{toolLabels.mentions}</span>
          {mentions > 0 && <span className="badge badge-mention">{mentions}</span>}
        </button>
        {editButton}
      </div>
      <div className="sidebar-scroll">
        <SortableArea className="network-groups" rows={rows}>
          {emptyList("pinned", pinned, [...direct, ...inNetworks])}
          {pinned.length > 0 && (
            <SidebarGroup name="pinned" badge={pinnedBadge} emptied={emptied("pinned", pinned)}>
              <ul>{pinned.map(entry => room(entry, true))}</ul>
            </SidebarGroup>
          )}
          {directActions.length === 0 && emptyList("direct", direct, pinned)}
          {direct.length > 0 ? (
            <SidebarGroup name="direct" badge={directBadge} emptied={emptied("direct", direct)} head={directHead}>
              <ul>{direct.map(entry => room(entry, true))}</ul>
            </SidebarGroup>
          ) : directActions.length > 0 && (
            <section className="sidebar-group" data-group="direct" data-drop-list="direct" data-closed={sectionFolds.direct.read() ? "" : undefined} aria-label={groupLabels.direct}>
              {directHead(<h2 className="list-label"><span>{groupLabels.direct}</span></h2>)}
            </section>
          )}
          {sections}
        </SortableArea>
      </div>
      {quietAction}
      <div className="sidebar-foot">
        <button type="button" className="tool add-network" onClick={onAddNetwork}>
          <Plus size={15} aria-hidden />
          <span>{toolLabels.add}</span>
        </button>
        <IconAction label={toolLabels.themes} onClick={onAppearance}>
          <Palette aria-hidden />
        </IconAction>
        <IconAction label={toolLabels.settings} keys={keys(panelKeys.settings)} onClick={onSettings}>
          <Settings aria-hidden />
        </IconAction>
      </div>
    </nav>
  )
}

type RoomProps = Pick<Props, "onPick" | "onLeave" | "onQuiet" | "onChannelSettings" | "onDelete"> & {
  readonly up: BufferId | undefined
  readonly down: BufferId | undefined
  readonly inTabs: boolean
  readonly movable: boolean
  readonly editing: boolean
  readonly buffer: Buffer
  readonly network: NetworkStatus
  readonly grouped: boolean
  readonly unreadBadges: Preferences["unreadBadges"]
  readonly tucked: boolean
  readonly active: boolean
  readonly linkPreviews: boolean
  readonly mentionControls: boolean
}

const Room = memo(function Room({ buffer, network, grouped, unreadBadges, tucked, active, up, down, linkPreviews, mentionControls, inTabs, movable, editing, onPick, onLeave, onQuiet, onChannelSettings, onDelete }: RoomProps) {
  const session = useSession()
  const row = useRowFocus(buffer.id)
  const drag = useDragRow(buffer.id, !movable || tucked)
  const { groups, mute, preview } = roomMenu(buffer, network, { linkPreviews }, { up, down, mentionControls })
  const shift = (step: "up" | "down") => {
    const move = roomMoves(session.getState(), buffer.id, readCollapsed(inTabs))[step]
    if (move) session.moveConversation(buffer.id, move)
  }
  const toggleMute = () => session.mute(mute.target, mute.muted)
  const togglePreviews = () => {
    session.choosePreviews(buffer.id, preview.choice)
    toast(preview.notice)
  }
  const run: Record<RoomCommand, () => void> = {
    pause: () => onQuiet(buffer.id),
    pin: () => session.orderBuffer(buffer.id, true),
    unpin: () => session.orderBuffer(buffer.id, false),
    up: () => shift("up"),
    down: () => shift("down"),
    read: () => session.markRead(buffer.id),
    mute: toggleMute,
    unmute: toggleMute,
    show: togglePreviews,
    hide: togglePreviews,
    exclude: () => session.excludeMentions(buffer.id, true),
    include: () => session.excludeMentions(buffer.id, false),
    settings: () => onChannelSettings(buffer.id),
    leave: () => onLeave(buffer, "/part"),
    close: () => onLeave(buffer, "/close"),
    delete: () => onDelete(buffer.id),
  }
  const actions = groups.map((group) => group.map(({ command, ...item }) => ({ ...item, icon: roomIcons[command], run: run[command] })))
  const { muted, waiting: unread, badge } = roomActivity(buffer, network, unreadBadges)
  return (
    <li {...drag.row} className="tuck-row" data-tucked={tucked ? "" : undefined} data-editing={editing ? "" : undefined} inert={tucked}>
      <ActionMenu actions={actions}>
        <div className="tuck room-row">
          <button
            ref={row}
            type="button"
            className="room"
            aria-current={active ? "page" : undefined}
            data-muted={muted ? "" : undefined}
            data-unread={unread ? "" : undefined}
            aria-description={unread && !badge ? toolLabels.unread : undefined}
            onPointerEnter={() => session.warm(buffer.id)}
            onFocus={() => session.warm(buffer.id)}
            onClick={() => onPick(buffer.id)}
          >
            {buffer.kind === "query" && <MessageSquare className="room-icon" size={15} aria-hidden />}
            <span className="room-name">{buffer.name}</span>
            {muted && <BellOff size={13} aria-label="Muted" />}
            <Badge value={badge} />
            {grouped && <span className="room-network" title={network.name}>{network.name}</span>}
          </button>
          {buffer.kind === "query" && !buffer.closed && (
            <button ref={swipeToReveal} type="button" className="room-close" aria-label={`${closePrivateChat} with ${buffer.name}`} title={closePrivateChat} onClick={run.close}>
              <roomIcons.close size={15} aria-hidden />
              <span>{closeSwipe}</span>
            </button>
          )}
        </div>
      </ActionMenu>
      {editing && !tucked && <span {...drag.handle} className="room-handle" aria-hidden><GripVertical /></span>}
    </li>
  )
})

const emptyHints = { pinned: arrangeLabels.empty, direct: arrangeLabels.unpin }

function EmptyList({ name, editing, accepts, inTabs }: { readonly inTabs: boolean; readonly name: "pinned" | "direct"; readonly editing: boolean; readonly accepts: (id: BufferId) => boolean }) {
  const lifted = useLifted()
  if (!editing && (lifted === null || !accepts(lifted))) return null
  const closed = !inTabs && sectionFolds[name].read()
  return (
    <section className="empty-list" data-group={name} data-over={editing ? undefined : ""} data-closed={closed ? "" : undefined} aria-label={groupLabels[name]}>
      {editing && <h2 className="list-label" data-slide="">{groupLabels[name]}</h2>}
      {!editing && name === "pinned" && (
        <h2 className="list-label added-label">
          {inTabs ? groupLabels.pinned : <><span>{groupLabels.pinned}</span><ChevronDown size={14} data-state={closed ? "closed" : "open"} aria-hidden /></>}
        </h2>
      )}
      <p data-drop-list={name} data-slide={editing || name === "direct" ? "" : undefined}>{editing || name === "pinned" ? emptyHints[name] : groupLabels.direct}</p>
    </section>
  )
}

function Badge({ value }: { value: ReturnType<typeof roomActivity>["badge"] }) {
  return value && <span className={value.mention ? "badge badge-mention" : "badge"} aria-label={value.title}>{value.label}</span>
}

function SidebarGroup({ name, badge, emptied, head = (label) => label, children }: {
  name: keyof typeof sectionFolds
  emptied?: "hint" | "gone" | undefined
  badge: ReturnType<typeof roomActivity>["badge"]
  head?: (label: ReactNode) => ReactNode
  children: ReactNode
}) {
  const preference = sectionFolds[name]
  const closed = preference.useValue()
  const unread = useSidebar().groups.unreadGroups[name] && closed
  const id = useId()
  return (
    <section className="sidebar-group" data-group={name} data-drop-list={name === "following" ? undefined : name} data-closed={closed ? "" : undefined} data-emptied={emptied} aria-label={groupLabels[name]}>
      {head(<button
        className="list-label" type="button" data-slide="" aria-expanded={!closed} aria-controls={id}
        data-unread={unread ? "" : undefined} aria-description={unread && !badge ? toolLabels.unread : undefined}
        onClick={() => preference.write(!closed)}
      >
        <span>{groupLabels[name]}</span>
        {closed && <Badge value={badge} />}
        <ChevronDown size={14} data-state={closed ? "closed" : "open"} aria-hidden />
      </button>)}
      {emptied === "hint" && name !== "following" && <p className="left-hint" aria-hidden>{emptyHints[name]}</p>}
      <div id={id} hidden={closed}>{children}</div>
    </section>
  )
}

type NetworkRowProps = {
  readonly section: NetworkSection
  readonly shut: boolean
  readonly mentionControls: boolean
  readonly canReset: boolean
  readonly onFold: (fold: boolean) => void
  readonly onMarkAllRead: () => void
  readonly onConversation: (privateChat: boolean) => void
  readonly onEdit: () => void
  readonly onRemove: () => void
  readonly onManageChats: () => void
  readonly onReset: () => void
  readonly onPick: (buffer: BufferId) => void
  readonly grip: Grip
  readonly moves: { readonly up: (() => void) | null; readonly down: (() => void) | null }
  readonly children: ReactNode
}

function NetworkRow({ section, shut, mentionControls, canReset, onFold, onMarkAllRead, onConversation, onEdit, onRemove, onManageChats, onReset, onPick, grip, moves, children }: NetworkRowProps) {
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
    notices: () => { if (server) session.excludeMentions(server.id, !server.mentionsExcluded) },
    up: () => moves.up?.(),
    down: () => moves.down?.(),
    manage: onManageChats,
    reset: onReset,
    edit: onEdit,
    connect: toggle,
    disconnect: toggle,
    remove: onRemove,
  }
  const actions: Actions = networkMenu(section, shut, mentionControls, canReset).map((group) =>
    group.map(({ command, ...item }) => ({ ...item, icon: networkIcons[command], run: run[command] })),
  )
  return (
    <ActionMenu actions={actions} holdOpens={false}>
      <div className="network-row" data-slide="" {...grip}>
        {children}
        <ActionMenuButton actions={actions} label={`${network.name} options`} className="network-menu" waitForTap align="start" edgeGap={8} />
        <GripVertical className="network-grip" aria-hidden />
      </div>
    </ActionMenu>
  )
}
