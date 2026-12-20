import { AtSign, CheckCheck, CornerDownRight, Hash, History, Menu, MessagesSquare, Palette, Plus, Settings } from "lucide-react"
import { useId, useState, type ReactNode } from "react"

import { groupLabels, toolLabels, type sidebarFor } from "@/core/presentation"
import type { Buffer } from "@/protocol"

import { IconAction, useSession } from "../kit"
import { useSidebar } from "./context"

function UnreadNumber({ value }: { value: number }) {
  return value > 0 ? <span aria-hidden className="phone-number">{value > 999 ? "999+" : value}</span> : null
}

export function PhoneMenu({ onOpen }: { onOpen: (started: number) => void }) {
  const { elsewhere } = useSidebar().groups.overview.counts
  return (
    <IconAction
      label="Show networks and channels"
      className="phone-menu"
      aria-description={elsewhere > 0 ? `${elsewhere} unread in other conversations` : undefined}
      data-pane-toggle=""
      onClick={event => onOpen(event.timeStamp)}
    >
      <Menu aria-hidden />
      <UnreadNumber value={elsewhere} />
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
  onJump: () => void
  search: OverviewSearch
  onAddNetwork: () => void
  onAppearance: () => void
  onSettings: () => void
}

export function PhoneOverview({ current, overview, channels, direct, quietAction, onJump, search, onAddNetwork, onAppearance, onSettings }: Props) {
  const session = useSession()
  const [tab, choose] = useState<typeof tabs[number]["key"]>(current?.kind === "query" ? "direct" : "channels")
  const list = useId()
  const searching = tab === "mentions" || tab === "history"
  const { counts, unread } = overview
  return (
    <nav className="sidebar phone-overview" aria-label={groupLabels.sidebar}>
      <div className="phone-brand">
        <p className="brand">blabbrr</p>
        <IconAction className="add-network" label={toolLabels.add} onClick={onAddNetwork}><Plus aria-hidden /></IconAction>
        <IconAction label={toolLabels.themes} onClick={onAppearance}><Palette aria-hidden /></IconAction>
        <IconAction label={toolLabels.settings} onClick={onSettings}><Settings aria-hidden /></IconAction>
      </div>
      {!searching && (
        <div className="overview-tools">
          <button type="button" className="tool" onClick={onJump}>
            <CornerDownRight size={16} aria-hidden />
            Jump to
          </button>
          {unread.length > 0 && (
            <button type="button" className="overview-clear" aria-label={toolLabels.markAll} onClick={() => unread.forEach(id => session.markRead(id))}>
              <CheckCheck aria-hidden size={16} />
              Mark all read
            </button>
          )}
        </div>
      )}
      <div key={tab} id={list} className={searching ? "overview-search" : "sidebar-scroll"}>
        {searching ? (
          search(tab === "mentions" ? "mentions" : "everywhere")
        ) : (
          <div className="network-groups">
            {tab === "channels" ? channels : direct}
            {quietAction}
          </div>
        )}
      </div>
      <div className="sidebar-foot overview-dock" role="group" aria-label="Browse conversations">
        {tabs.map(({ key, label, icon: Icon }) => {
          const count = key === "direct" || key === "mentions" ? counts[key] : 0
          return (
            <button
              type="button"
              key={key}
              aria-pressed={key === tab}
              aria-controls={list}
              aria-description={count ? `${count} unread` : undefined}
              onClick={() => choose(key)}
            >
              <span className="overview-icon">
                <Icon aria-hidden size={20} />
                <UnreadNumber value={count} />
              </span>
              <span>{label}</span>
            </button>
          )
        })}
      </div>
    </nav>
  )
}
