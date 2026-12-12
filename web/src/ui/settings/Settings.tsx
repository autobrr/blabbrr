import { ChevronLeft, ChevronRight, X } from "lucide-react"
import { useEffect, useId, useRef, useState } from "react"
import { flushSync } from "react-dom"

import { layout, settingsPanel, settingsSummaries } from "@/core/presentation"
import type { BufferId, MessageId, NetworkId } from "@/protocol"

import { AccountSettings } from "../account"
import { DeviceAlerts, useDeviceStatus } from "../alerts"
import { Panel, useMediaQuery, useSessionState } from "../kit"
import { PingWords, usePingCount } from "../mentions"
import { NetworkSettings } from "../networks"
import { Button, DialogClose } from "../primitives"
import { PreferenceControls } from "./PreferenceControls"
import { sections, type SettingsSection } from "./sections"
import { textSize } from "./text"
import { TextSettings } from "./TextSettings"

type Actions = {
  readonly onJump: (buffer: BufferId, message: MessageId) => void
  readonly onAddNetwork: () => void
  readonly onEditNetwork: (network: NetworkId) => void
  readonly onRemoveNetwork: (network: NetworkId) => void
}

type Props = Actions & {
  readonly open: boolean
  readonly section: SettingsSection | null
  readonly onClose: () => void
}

export function Settings({ open, section, onClose, ...actions }: Props) {
  return (
    <Panel open={open} onClose={onClose} name="settings" title="Settings">
      <SettingsBody start={section} {...actions} />
    </Panel>
  )
}

type Direction = "forward" | "back"

function moving(direction: Direction, change: () => void) {
  if (typeof document.startViewTransition !== "function" || matchMedia("(prefers-reduced-motion: reduce)").matches) {
    change()
    return
  }
  document.startViewTransition({ update: () => flushSync(change), types: [`settings-${direction}`] })
}

function SettingsBody({ start, ...actions }: Actions & { readonly start: SettingsSection | null }) {
  const split = useMediaQuery("(min-width: " + String(layout.split) + "rem)")
  const [chosen, setChosen] = useState<SettingsSection | null>(start)
  const rows = useRef(new Map<SettingsSection, HTMLButtonElement>())
  const back = useRef<HTMLButtonElement>(null)
  const focusNext = useRef<"back" | SettingsSection | null>(null)
  const headingId = useId()
  const { shown, view, heading, title } = settingsPanel(chosen, split)
  const summaries = useSummaries()
  const columns = split ? `minmax(11rem, ${String(layout.settingsNav)}rem) minmax(0, 1fr)` : undefined

  useEffect(() => {
    const target = focusNext.current
    focusNext.current = null
    if (target === "back") {
      back.current?.focus({ preventScroll: true })
    } else if (target !== null) {
      rows.current.get(target)?.focus({ preventScroll: true })
    }
  }, [view, shown])

  const pick = (section: SettingsSection) => {
    if (split) {
      setChosen(section)
      return
    }
    focusNext.current = "back"
    moving("forward", () => setChosen(section))
  }

  const leave = () => {
    focusNext.current = shown
    moving("back", () => setChosen(null))
  }

  return (
    <>
      <header className="sheet-head settings-head">
        {view === "section" && (
          <Button ref={back} type="button" variant="ghost" size="icon" aria-label="Back to Settings" onClick={leave}>
            <ChevronLeft aria-hidden />
          </Button>
        )}
        <p className="sheet-title" aria-hidden>
          {title}
        </p>
        <DialogClose asChild>
          <Button type="button" variant="ghost" size="icon" aria-label="Close">
            <X aria-hidden />
          </Button>
        </DialogClose>
      </header>
      <div className="settings" data-view={view} style={{ gridTemplateColumns: columns }}>
        {view !== "section" && (
          <nav className="settings-nav" aria-label="Settings sections">
            <ul>
              {sections.map(({ id, title, icon: Icon }) => (
                <li key={id}>
                  <button
                    ref={(element) => {
                      if (element === null) {
                        rows.current.delete(id)
                      } else {
                        rows.current.set(id, element)
                      }
                    }}
                    type="button"
                    data-section={id}
                    aria-current={view === "split" && shown === id ? "true" : undefined}
                    onClick={() => pick(id)}
                  >
                    <Icon aria-hidden />
                    <span className="settings-nav-text">
                      <span>{title}</span>
                      <small>{summaries[id]}</small>
                    </span>
                    {view === "index" && <ChevronRight aria-hidden className="settings-nav-go" />}
                  </button>
                </li>
              ))}
            </ul>
          </nav>
        )}
        {shown !== null && (
          <section key={shown} className="settings-section sheet-body" aria-labelledby={headingId} data-section={shown}>
            <h2 id={headingId} className="settings-heading">
              {heading}
            </h2>
            <SectionBody section={shown} {...actions} />
          </section>
        )}
      </div>
    </>
  )
}

function SectionBody({ section, onJump, onAddNetwork, onEditNetwork, onRemoveNetwork }: Actions & { readonly section: SettingsSection }) {
  const pingsId = useId()
  const deviceId = useId()
  switch (section) {
    case "chat":
      return <PreferenceControls section="chat" />
    case "interface":
      return (
        <>
          <TextSettings />
          <PreferenceControls section="interface" />
        </>
      )
    case "notifications":
      return (
        <>
          <section className="setting" aria-labelledby={pingsId}>
            <h3 id={pingsId}>What pings you</h3>
            <PingWords onJump={onJump} />
          </section>
          <section className="setting" aria-labelledby={deviceId}>
            <h3 id={deviceId}>This device</h3>
            <DeviceAlerts />
          </section>
        </>
      )
    case "networks":
      return <NetworkSettings onAdd={onAddNetwork} onEdit={onEditNetwork} onRemove={onRemoveNetwork} />
    case "account":
      return <AccountSettings />
    default:
      return section satisfies never
  }
}

function useSummaries() {
  const preferences = useSessionState((state) => state.preferences)
  const networks = useSessionState((state) => state.networks)
  const username = useSessionState((state) => state.username)
  return settingsSummaries({ preferences, networks, username }, textSize.useValue(), usePingCount(), useDeviceStatus())
}
