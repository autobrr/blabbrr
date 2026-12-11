import { ChevronLeft, ChevronRight, X } from "lucide-react"
import { useEffect, useId, useRef, useState } from "react"
import { flushSync } from "react-dom"

import type { BufferId, MessageId, NetworkId } from "@/protocol"

import { AccountSettings, useAccountSummary } from "../account"
import { DeviceAlerts, useAlertsSummary } from "../alerts"
import { Panel, useMediaQuery, useSessionState } from "../kit"
import { PingWords, usePingSummary } from "../mentions"
import { NetworkSettings, useNetworksSummary } from "../networks"
import { Button, DialogClose } from "../primitives"
import { ChatSettings, useChatSummary } from "./ChatSettings"
import { MutedSettings } from "./MutedSettings"
import { NetworkClickSettings } from "./NetworkClickSettings"
import { NetworkIconSettings } from "./NetworkIconSettings"
import { PreviewSettings, usePreviewSummary } from "./PreviewSettings"
import { sections, titleOf, type SettingsSection } from "./sections"
import { textLabels, textSize } from "./text"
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
    <Panel open={open} onClose={onClose} name="settings" title="Settings" className="sm:h-[min(40rem,calc(100dvh-2*var(--panel-gap)))]">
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
  const split = useMediaQuery("(min-width: 40rem)")
  const [chosen, setChosen] = useState<SettingsSection | null>(start)
  const rows = useRef(new Map<SettingsSection, HTMLButtonElement>())
  const back = useRef<HTMLButtonElement>(null)
  const focusNext = useRef<"back" | SettingsSection | null>(null)
  const headingId = useId()
  const shown = chosen ?? (split ? "chat" : null)
  const view = split ? "split" : shown === null ? "index" : "section"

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
          {view === "section" && shown !== null ? titleOf(shown) : "Settings"}
        </p>
        <DialogClose asChild>
          <Button type="button" variant="ghost" size="icon" aria-label="Close">
            <X aria-hidden />
          </Button>
        </DialogClose>
      </header>
      <div className="settings" data-view={view}>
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
                      <Summary section={id} />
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
              {titleOf(shown)}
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
      return (
        <>
          <ChatSettings />
          <PreviewSettings />
        </>
      )
    case "interface":
      return (
        <>
          <TextSettings />
          <MutedSettings />
          <NetworkClickSettings />
          <NetworkIconSettings />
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

function Summary({ section }: { readonly section: SettingsSection }) {
  switch (section) {
    case "chat":
      return <ChatSummary />
    case "interface":
      return <InterfaceSummary />
    case "notifications":
      return <NotificationsSummary />
    case "networks":
      return <NetworksSummary />
    case "account":
      return <AccountSummary />
    default:
      return section satisfies never
  }
}

function ChatSummary() {
  return <small>{`${useChatSummary()}. ${usePreviewSummary()}.`}</small>
}

function InterfaceSummary() {
  const size = textSize.useValue()
  const gathered = useSessionState((state) => state.preferences.gatherMuted)
  return <small>{`${textLabels[size]} text. Muted networks ${gathered ? "gathered at the end" : "left in place"}.`}</small>
}

function NotificationsSummary() {
  const pings = usePingSummary()
  const device = useAlertsSummary()
  return <small>{`${pings}. ${device}.`}</small>
}

function NetworksSummary() {
  return <small>{useNetworksSummary()}</small>
}

function AccountSummary() {
  return <small>{useAccountSummary()}</small>
}
