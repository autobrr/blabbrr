import { AtSign, Menu, PanelLeftClose, PanelLeftOpen, Search, Users } from "lucide-react"
import { useCallback, useEffect, useRef, useState } from "react"

import { draftReply, layout, mentionCount, networkLocation, panelKeys, stageBanner, stageContent, unavailable } from "@/core/presentation"
import type { Pending } from "@/core/timeline"
import type { BufferId, Message, MessageId, NetworkId } from "@/protocol"

import { Gate } from "../account"
import { ChannelSettings } from "../channel"
import { changeDraft, Composer, mentionInDraft } from "../composer"
import { IconAction, keys, placeName, plural, useMediaQuery, useSession, useSessionState } from "../kit"
import { MembersList, MembersPanel, useMembers } from "../members"
import { NetworkEditor, RemoveNetwork } from "../networks"
import { Palette } from "../palette"
import { Panes, type Pane } from "../panes"
import { Button, toast, Toaster } from "../primitives"
import { SearchDialog, type SearchRequest } from "../search"
import { Settings, type SettingsSection } from "../settings"
import { SetupDialog } from "../setup"
import { Sidebar } from "../sidebar"
import { ThemePicker } from "../theme"
import { TimelineView } from "../timeline"
import { TopicLine } from "../topic"
import { columns } from "./columns"
import { useDocked } from "./panels"

type Panel =
  | { readonly kind: "search"; readonly request: SearchRequest }
  | { readonly kind: "setup"; readonly from?: SettingsSection }
  | { readonly kind: "palette" }
  | { readonly kind: "appearance" }
  | { readonly kind: "settings"; readonly section: SettingsSection | null }
  | { readonly kind: "edit"; readonly from?: SettingsSection }
  | { readonly kind: "remove"; readonly from?: SettingsSection }
  | { readonly kind: "members" }
  | { readonly kind: "channel"; readonly buffer: BufferId }
  | null

const noticeToast = "session-notice"

export function AppNotices() {
  return (
    <Toaster
      position="top-center"
      duration={layout.toastMs}
      toastOptions={{ actionButtonStyle: { minWidth: layout.toastActionMinWidth } }}
      gap={layout.toastGap}
      offset={layout.toastOffset}
      mobileOffset={layout.toastMobileOffset}
    />
  )
}

export function AppShell() {
  const session = useSession()
  const auth = useSessionState((state) => state.auth)

  useEffect(() => {
    session.start()
    return () => session.stop()
  }, [session])

  useEffect(() => {
    const report = () => session.attend(document.visibilityState === "visible" && document.hasFocus())
    report()
    document.addEventListener("visibilitychange", report)
    window.addEventListener("focus", report)
    window.addEventListener("blur", report)
    return () => {
      document.removeEventListener("visibilitychange", report)
      window.removeEventListener("focus", report)
      window.removeEventListener("blur", report)
    }
  }, [session])

  switch (auth) {
    case "checking":
      return <main className="gate" aria-busy="true" />
    case "setup":
    case "locked":
      return <Gate key={auth} mode={auth} />
    case "unreachable":
      return (
        <main className="gate">
          <div className="gate-card" role="alert">
            <p className="brand">blabbrr</p>
            <p>{unavailable.message}</p>
            <Button type="button" onClick={() => session.start()}>
              {unavailable.retry}
            </Button>
          </div>
        </main>
      )
    case "open":
      return <Chat />
    default:
      return auth satisfies never
  }
}

function Chat() {
  const session = useSession()
  const wide = useMediaQuery("(min-width: " + String(layout.wide) + "rem)")
  const roomy = useMediaQuery("(min-width: " + String(layout.roomy) + "rem)")
  const docked = useDocked()
  const peopleButton = useRef<HTMLButtonElement>(null)
  const touch = !useMediaQuery("(hover: hover) and (pointer: fine)")
  const [panel, setPanel] = useState<Panel>(null)
  const [pane, setPane] = useState<Pane>("chat")
  const [subject, setSubject] = useState<NetworkId | null>(null)
  const subjectStatus = useSessionState((state) => state.networks.find((entry) => entry.id === subject) ?? null)
  const content = useSessionState(stageContent)
  const banner = useSessionState(stageBanner)
  const notice = useSessionState((state) => state.notice)
  const buffer = useSessionState((state) => state.buffers.find((entry) => entry.id === state.active) ?? null)
  const timeline = useSessionState((state) => (state.active === null ? null : (state.timelines.get(state.active) ?? null)))
  const network = useSessionState((state) => {
    const open = state.buffers.find((entry) => entry.id === state.active)
    return state.networks.find((entry) => entry.id === open?.network) ?? null
  })
  const mentions = useSessionState((state) => mentionCount(state.buffers))
  const { members, nicks } = useMembers(buffer, network?.nick ?? "")

  const close = useCallback(() => setPanel((current) => (current !== null && "from" in current && current.from !== undefined ? { kind: "settings", section: current.from } : null)), [])
  const openSettings = useCallback((section: SettingsSection | null) => setPanel({ kind: "settings", section }), [])
  const openSearch = useCallback((request: SearchRequest) => setPanel({ kind: "search", request }), [])
  const searching = panel?.kind === "search"

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (!(event.ctrlKey || event.metaKey) || event.altKey || event.shiftKey) {
        return
      }
      const key = event.key.toUpperCase()
      if (key === panelKeys.jump) {
        event.preventDefault()
        setPanel((current) => (current?.kind === "palette" ? null : { kind: "palette" }))
      } else if (key === panelKeys.search && !searching) {
        event.preventDefault()
        openSearch({ text: "" })
      } else if (key === panelKeys.settings) {
        event.preventDefault()
        setPanel((current) => (current?.kind === "settings" ? null : { kind: "settings", section: null }))
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [openSearch, searching])

  useEffect(() => {
    if (notice === null) {
      toast.dismiss(noticeToast)
      return
    }
    const seen = () => session.dismissNotice()
    toast(notice, { id: noticeToast, duration: layout.sessionNoticeMs, onDismiss: seen, onAutoClose: seen })
  }, [notice, session])

  const pick = useCallback(
    (id: BufferId) => {
      session.open(id)
      setPanel(null)
      setPane("chat")
    },
    [session],
  )
  const jump = useCallback(
    (id: BufferId, message: MessageId) => {
      session.jump(id, message)
      setPanel(null)
      setPane("chat")
    },
    [session],
  )
  const bufferId = buffer?.id
  const reply = useCallback(
    (message: Message) => {
      if (bufferId !== undefined) {
        changeDraft(bufferId, { replyTo: draftReply(message) })
      }
    },
    [bufferId],
  )
  const edit = useCallback(
    (pending: Pending) => {
      if (bufferId !== undefined && session.discard(bufferId, pending.tag)) {
        changeDraft(bufferId, { text: pending.text, quote: pending.quote, replyTo: pending.reply ?? null })
      }
    },
    [bufferId, session],
  )

  const mention = useCallback(
    (nick: string) => {
      if (bufferId !== undefined) {
        mentionInDraft(bufferId, nick)
      }
      setPanel(null)
      setPane("chat")
    },
    [bufferId],
  )

  const showMentions = () => openSearch({ text: "", scope: "mentions" })
  const sidebar = (
    <Sidebar
      onPick={pick}
      onJump={() => setPanel({ kind: "palette" })}
      onSearch={() => openSearch({ text: "" })}
      onMentions={showMentions}
      onAddNetwork={() => setPanel({ kind: "setup" })}
      onEditNetwork={(id) => {
        setSubject(id)
        setPanel({ kind: "edit" })
      }}
      onRemoveNetwork={(id) => {
        setSubject(id)
        setPanel({ kind: "remove" })
      }}
      onChannelSettings={(id) => setPanel({ kind: "channel", buffer: id })}
      onAppearance={() => setPanel({ kind: "appearance" })}
      onSettings={() => openSettings(null)}
    />
  )
  const channelSettings = buffer?.kind === "channel" && !buffer.closed ? () => setPanel({ kind: "channel", buffer: buffer.id }) : null
  const location = network === null ? null : networkLocation(network, buffer?.kind === "server")
  const name = buffer === null ? "blabbrr" : placeName(buffer, network === null ? [] : [network])
  const people = members.list?.length
  const channelsDocked = wide && docked.channels
  const peopleFit = wide && (roomy || !docked.channels)
  const peopleDocked = peopleFit && docked.people && members.state !== "none"
  const showPeople = people === undefined ? `Show the people in ${name}` : `Show the ${plural(people, "person", "people")} in ${name}`
  const hidePeople = () => {
    docked.toggle("people")
    requestAnimationFrame(() => {
      if (document.activeElement === null || document.activeElement === document.body) {
        peopleButton.current?.focus()
      }
    })
  }

  const stage = (
    <main className="stage">
      <header className="stage-head">
        {wide ? (
          <IconAction label={docked.channels ? "Hide the channel list" : "Show the channel list"} onClick={() => docked.toggle("channels")}>
            {docked.channels ? <PanelLeftClose aria-hidden /> : <PanelLeftOpen aria-hidden />}
            {!docked.channels && mentions > 0 && <span className="dot" aria-label={`${mentions} mentions`} />}
          </IconAction>
        ) : (
          <IconAction label="Show networks and channels" onClick={() => setPane("start")}>
            <Menu aria-hidden />
            {mentions > 0 && <span className="dot" aria-label={`${mentions} mentions`} />}
          </IconAction>
        )}
        <div className="stage-title">
          <h1>{name}</h1>
          {network !== null && location !== null && (
            <p data-phase={network.phase}>
              <span className="stage-where">
                {location.where}
                {location.note !== "" && <span className="stage-phase"> is {location.note}</span>}
              </span>
              {buffer !== null && <TopicLine key={buffer.id} buffer={buffer} place={name} onSettings={channelSettings ?? undefined} />}
            </p>
          )}
        </div>
        {members.state !== "none" && (
          <IconAction
            ref={peopleButton}
            label={peopleDocked ? "Hide the people list" : showPeople}
            size="sm"
            className="head-people h-9"
            aria-busy={members.state === "loading"}
            onClick={() => (!wide ? setPane("end") : peopleFit ? docked.toggle("people") : setPanel({ kind: "members" }))}
          >
            <Users aria-hidden />
            <span aria-hidden>{people ?? "–"}</span>
          </IconAction>
        )}
        <IconAction label="Search history" keys={keys(panelKeys.search)} onClick={() => openSearch({ text: "" })}>
          <Search aria-hidden />
        </IconAction>
        <IconAction label="Show mentions of you" onClick={showMentions}>
          <AtSign aria-hidden />
          {mentions > 0 && <span className="dot" aria-hidden />}
        </IconAction>
      </header>
      {banner !== null && <p className="banner" role="status">{banner}</p>}
      {content.kind === "conversation" && buffer !== null && timeline !== null ? (
        <>
          <TimelineView key={buffer.id} buffer={buffer} name={name} timeline={timeline} nick={network?.nick ?? ""} nicks={nicks} onReply={reply} onEdit={edit} />
          <Composer members={members} key={`composer-${buffer.id}`} buffer={buffer} network={network} timeline={timeline} />
        </>
      ) : content.kind === "welcome" ? (
        <section className="welcome">
          <h2>{content.title}</h2>
          <p>{content.description}</p>
          <Button type="button" onClick={() => setPanel({ kind: "setup" })}>
            {content.action}
          </Button>
        </section>
      ) : (
        <div className="stage-blank" aria-busy={content.kind === "waiting"} />
      )}
    </main>
  )

  return (
    <div className="app" style={columns as React.CSSProperties} data-wide={wide ? "" : undefined} data-channels={channelsDocked ? "" : undefined} data-people={peopleDocked ? "" : undefined}>
      {wide ? (
        <>
          {channelsDocked && sidebar}
          {stage}
          {peopleDocked && (
            <aside className="people-dock" data-panel="members" aria-label={`People in ${name}`}>
              <MembersList members={members} key={buffer?.id ?? 0} buffer={buffer} name={name} me={network?.nick ?? ""} closeLabel="Hide the people list" onClose={hidePeople} onMention={mention} />
            </aside>
          )}
        </>
      ) : (
        <Panes
          shown={pane}
          onShown={setPane}
          start={sidebar}
          startLabel="Networks and channels"
          end={members.state === "none" ? null : <MembersList members={members} key={buffer?.id ?? 0} buffer={buffer} name={name} me={network?.nick ?? ""} onClose={() => setPane("chat")} onMention={mention} />}
          endLabel={`People in ${name}`}
        >
          {stage}
        </Panes>
      )}
      <Palette
        open={panel?.kind === "palette"}
        onClose={close}
        onPick={pick}
        onSearch={(text) => openSearch(text === "" ? { text } : { text, scope: "everywhere" })}
        onMentions={showMentions}
        onAddNetwork={() => setPanel({ kind: "setup" })}
        onAppearance={() => setPanel({ kind: "appearance" })}
        onSettings={openSettings}
        onChannelSettings={channelSettings}
        docking={wide ? { channels: docked.channels, people: peopleFit && members.state !== "none" ? docked.people : null, toggle: docked.toggle } : null}
      />
      <SearchDialog request={panel?.kind === "search" ? panel.request : null} scope={buffer} onClose={close} onJump={jump} />
      <SetupDialog open={panel?.kind === "setup"} onClose={close} />
      <NetworkEditor open={panel?.kind === "edit" && subjectStatus !== null} network={subject} name={subjectStatus?.name ?? ""} onClose={close} />
      <RemoveNetwork open={panel?.kind === "remove" && subjectStatus !== null} network={subjectStatus} onClose={close} />
      <ThemePicker open={panel?.kind === "appearance"} side={wide ? "right" : "bottom"} touch={touch} onClose={close} />
      <Settings
        open={panel?.kind === "settings"}
        section={panel?.kind === "settings" ? panel.section : null}
        onClose={close}
        onJump={jump}
        onAddNetwork={() => setPanel({ kind: "setup", from: "networks" })}
        onEditNetwork={(id) => {
          setSubject(id)
          setPanel({ kind: "edit", from: "networks" })
        }}
        onRemoveNetwork={(id) => {
          setSubject(id)
          setPanel({ kind: "remove", from: "networks" })
        }}
      />
      <ChannelSettings buffer={panel?.kind === "channel" ? panel.buffer : null} onClose={close} />
      <MembersPanel members={members} open={wide && !peopleDocked && panel?.kind === "members" && members.state !== "none"} onClose={close} buffer={buffer} name={name} me={network?.nick ?? ""} onMention={mention} />
    </div>
  )
}
