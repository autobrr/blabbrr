import { ChevronLeft, ChevronRight, X } from "lucide-react"
import { useEffect, useId, useRef, useState, useSyncExternalStore } from "react"
import { flushSync } from "react-dom"

import { layout, pingLabels, quietTitle, settingsPanel, settingsSummaries, type PingEditor } from "@/core/presentation"
import type { BufferId, MessageId, NetworkId } from "@/protocol"

import { AccountSettings } from "../account"
import { DeviceAlerts, useDeviceStatus } from "../alerts"
import { Panel, useMediaQuery, useSessionState } from "../kit"
import { PingWords, usePingEditor } from "../mentions"
import { NetworkSettings } from "../networks"
import { Button, DialogClose } from "../primitives"
import { useChatFont, useThemeState } from "../theme"
import { Destinations } from "./Destinations"
import { PreferenceControls } from "./PreferenceControls"
import { AppearanceSettings } from "./AppearanceSettings"
import { sections, type SettingsSection } from "./sections"
import { StorageSettings } from "./StorageSettings"
import { useTextSize } from "./text"

type Actions = {
  readonly onJump: (buffer: BufferId, message: MessageId) => void
  readonly onQuiet: () => void
  readonly onThemes: () => void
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
  const editor = usePingEditor(open)
  return (
    <Panel open={open} onClose={onClose} name="settings" title="Settings">
      <SettingsBody editor={editor} start={section} {...actions} />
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

function SettingsBody({ start, editor, ...actions }: Actions & { readonly editor: PingEditor; readonly start: SettingsSection | null }) {
  const split = useMediaQuery("(min-width: " + String(layout.split) + "rem)")
  const [chosen, setChosen] = useState<SettingsSection | null>(start)
  const rows = useRef(new Map<SettingsSection, HTMLButtonElement>())
  const back = useRef<HTMLButtonElement>(null)
  const focusNext = useRef<"back" | SettingsSection | null>(null)
  const headingId = useId()
  const { shown, view, heading, title } = settingsPanel(chosen, split)
  const summaries = useSummaries(editor)
  const columns = split
    ? `clamp(${String(layout.settingsNavMin)}rem, ${String(layout.settingsNavShare)}%, ${String(layout.settingsNav)}rem) minmax(0, 1fr)`
    : undefined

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
            <SectionBody editor={editor} section={shown} {...actions} />
          </section>
        )}
      </div>
    </>
  )
}

function SectionBody({ section, editor, onQuiet, onThemes, onJump, onAddNetwork, onEditNetwork, onRemoveNetwork }: Actions & { readonly editor: PingEditor; readonly section: SettingsSection }) {
  const pingsId = useId()
  const deviceId = useId()
  switch (section) {
    case "chat":
      return <PreferenceControls section="chat" />
    case "appearance":
      return <AppearanceSettings onThemes={onThemes} />
    case "interface":
      return <PreferenceControls section="interface" />
    case "notifications":
      return (
        <>
          <section className="setting" aria-labelledby={pingsId}>
            <h3 id={pingsId}>{pingLabels.title}</h3>
            <PingWords editor={editor} onJump={onJump} />
          </section>
          <PreferenceControls section="notifications" />
          <section className="setting" aria-labelledby={deviceId}>
            <h3 id={deviceId}>{pingLabels.device}</h3>
            <DeviceAlerts />
          </section>
          <div className="border-t p-4">
            <Button type="button" variant="outline" className="w-full" aria-haspopup="dialog" onClick={onQuiet}>{quietTitle}</Button>
          </div>
        </>
      )
    case "networks":
      return <NetworkSettings onAdd={onAddNetwork} onEdit={onEditNetwork} onRemove={onRemoveNetwork} />
    case "uploads":
      return <PreferenceControls section="uploads"><Destinations /></PreferenceControls>
    case "storage":
      return <StorageSettings />
    case "account":
      return <AccountSettings />
    default:
      return section satisfies never
  }
}

function useSummaries(editor: PingEditor) {
  const count = useSyncExternalStore(editor.subscribe, () => editor.get().words.length)
  const preferences = useSessionState((state) => state.preferences)
  const networks = useSessionState((state) => state.networks)
  const username = useSessionState((state) => state.username)
  const look = { theme: useThemeState().chosen.name, font: useChatFont().saved, size: useTextSize() }
  return settingsSummaries({ preferences, networks, username }, look, count, useDeviceStatus())
}
