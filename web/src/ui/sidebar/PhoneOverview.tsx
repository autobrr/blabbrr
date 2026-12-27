import { AtSign, CheckCheck, CornerDownRight, Hash, History, Menu, MessagesSquare, Palette, Plus, Settings } from "lucide-react"
import type { ReactNode } from "react"

import { groupLabels, toolLabels, type sidebarFor } from "@/core/presentation"
import type { Buffer } from "@/protocol"

import { IconAction, useSession, useSessionState } from "../kit"
import { Tabs } from "../primitives"
import { SortableArea, type RowDrag } from "../sortable"
import { useSidebar } from "./context"

function UnreadNumber({ badge }: { badge: { count: number; personal: boolean } | null }) {
  return badge && <span aria-hidden className="phone-number badge" data-personal={badge.personal ? "" : undefined}>{badge.count > 999 ? "999+" : badge.count}</span>
}

export function PhoneMenu({ onOpen }: { onOpen: (started: number) => void }) {
  const { backBadge } = useSidebar().groups.overview.counts
  return (
    <IconAction
      label="Show networks and channels"
      className="phone-menu"
      aria-description={backBadge ? `${backBadge.count} unread in other conversations` : undefined}
      data-pane-toggle=""
      onClick={event => onOpen(event.timeStamp)}
    >
      <Menu aria-hidden />
      <UnreadNumber badge={backBadge} />
    </IconAction>
  )
}

const tabs = [
  { key: "channels", label: toolLabels.channels, icon: Hash },
  { key: "direct", label: toolLabels.direct, icon: MessagesSquare },
  { key: "mentions", label: toolLabels.mentions, icon: AtSign },
  { key: "history", label: toolLabels.history, icon: History },
] as const

export type OverviewSearch = (scope: "mentions" | "everywhere") => ReactNode

type Props = {
  current: Buffer | null
  overview: ReturnType<typeof sidebarFor>["overview"]
  channels: ReactNode
  direct: ReactNode
  quietAction: ReactNode
  editButton: ReactNode
  rows: RowDrag
  onJump: () => void
  search: OverviewSearch
  onAddNetwork: () => void
  onAppearance: () => void
  onSettings: () => void
}

export function PhoneOverview({ current, overview, channels, direct, quietAction, editButton, rows, onJump, search, onAddNetwork, onAppearance, onSettings }: Props) {
  const session = useSession()
  const marking = useSessionState(state => state.markingAll)
  const { counts, unread } = overview
  const badges = {
    channels: null,
    direct: counts.directTab,
    mentions: counts.mentions > 0 ? { count: counts.mentions, personal: true } : null,
    history: null,
  }
  const rooms = (entries: ReactNode) => (
    <>
      <div className="overview-tools">
        <button type="button" className="tool" onClick={onJump}>
          <CornerDownRight size={16} aria-hidden />
          Jump to
        </button>
        {unread.length > 0 && (
          <button type="button" className="overview-clear" aria-label={toolLabels.markAll} disabled={marking} onClick={() => session.markAllRead(unread)}>
            <CheckCheck aria-hidden size={16} />
            Mark all read
          </button>
        )}
        {editButton}
      </div>
      <div className="sidebar-scroll">
        <SortableArea className="network-groups" rows={rows}>
          {entries}
          {quietAction}
        </SortableArea>
      </div>
    </>
  )
  return (
    <Tabs.Root asChild defaultValue={current?.kind === "query" ? "direct" : "channels"}>
      <nav className="sidebar phone-overview" aria-label={groupLabels.sidebar}>
        <div className="phone-brand">
          <p className="brand">blabbrr</p>
          <IconAction className="add-network" label={toolLabels.add} onClick={onAddNetwork}><Plus aria-hidden /></IconAction>
          <IconAction label={toolLabels.themes} onClick={onAppearance}><Palette aria-hidden /></IconAction>
          <IconAction label={toolLabels.settings} onClick={onSettings}><Settings aria-hidden /></IconAction>
        </div>
        <Tabs.List className="sidebar-foot overview-dock" aria-label="Browse conversations">
          {tabs.map(({ key, label, icon: Icon }) => {
            const badge = badges[key]
            return (
              <Tabs.Trigger key={key} value={key} aria-description={badge ? `${badge.count} unread` : undefined}>
                <span className="overview-icon">
                  <Icon aria-hidden size={20} />
                  <UnreadNumber badge={badge} />
                </span>
                <span>{label}</span>
              </Tabs.Trigger>
            )
          })}
        </Tabs.List>
        <Tabs.Content value="channels" className="overview-list">{rooms(channels)}</Tabs.Content>
        <Tabs.Content value="direct" className="overview-list">{rooms(direct)}</Tabs.Content>
        <Tabs.Content value="mentions" className="overview-search">{search("mentions")}</Tabs.Content>
        <Tabs.Content value="history" className="overview-search">{search("everywhere")}</Tabs.Content>
      </nav>
    </Tabs.Root>
  )
}
