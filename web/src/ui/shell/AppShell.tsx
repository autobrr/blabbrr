import { AtSign, Check, PanelLeftClose, PanelLeftOpen, Search, Users, X } from "lucide-react"
import { useCallback, useEffect, useEffectEvent, useMemo, useRef, useState } from "react"

import { autobrrDialog, catalog, closePrivateChat, composerPanel, conversationTarget, nickActions, draftReply, layout, memberButton, mentionCount, networkLocation, sidebarFor, unreadTarget, panelKeys, quickScope, sidePanels, stageBanner, stageContent, unavailable, uploadDialog, toolLabels, trackerWording } from "@/core/presentation"
import type { Pending } from "@/core/timeline"
import type { Buffer, BufferId, Message, MessageId, NetworkId } from "@/protocol"

import { AppearanceOffer, Gate } from "../account"
import { ChannelSettings } from "../channel"
import { Composer, createDrafts } from "../composer"
import { NickActions, nickIcons, showFailure, dismissActionMenus, IconAction, applePlatform, keys, placeName, useMediaQuery, useSession, useSessionState, uploadAccess } from "../kit"
import { MembersList, MembersPanel, useMembers, useModeration } from "../members"
import { ConversationDialog, DeleteConversation, ManageChats, NetworkEditor, OperatorDialog, RemoveNetwork, ResetOrder } from "../networks"
import { Palette, QuietDialog, Shortcuts } from "../palette"
import { Panes, type ShowPane } from "../panes"
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogTitle, Button, dialogFocus, toast, Toaster } from "../primitives"
import { SearchBody, SearchDialog, type SearchRequest } from "../search"
import { Settings, type SettingsSection } from "../settings"
import { SetupDialog } from "../setup"
import { PhoneMenu, readCollapsed, Sidebar, SidebarProvider } from "../sidebar"
import { ThemePicker, useThemeState } from "../theme"
import { TimelineView } from "../timeline"
import { TopicLine } from "../topic"
import { columns } from "./columns"
import { useDocked } from "./panels"

type Panel =
  | { readonly kind: "search"; readonly request: SearchRequest }
  | { readonly kind: "setup"; readonly from?: SettingsSection }
  | { readonly kind: "quiet"; readonly room: BufferId | null; readonly from?: SettingsSection }
  | { readonly kind: "conversation"; readonly privateChat: boolean }
  | { readonly kind: "palette" }
  | { readonly kind: "shortcuts" }
  | { readonly kind: "appearance"; readonly from?: SettingsSection }
  | { readonly kind: "settings"; readonly section: SettingsSection | null }
  | { readonly kind: "edit"; readonly from?: SettingsSection }
  | { readonly kind: "remove"; readonly from?: SettingsSection }
  | { readonly kind: "reset"; readonly channelsOf: NetworkId | null }
  | { readonly kind: "chats" }
  | { readonly kind: "members" }
  | { readonly kind: "topic"; readonly buffer: BufferId }
  | { readonly kind: "channel"; readonly buffer: BufferId }
  | { readonly kind: "delete"; readonly buffer: BufferId }
  | null

const layerOpen = () => document.querySelector(
  ':is([role="menu"], [role="dialog"], [role="alertdialog"])[data-state="open"], [role="dialog"][aria-modal="true"], [data-lifted]',
) !== null

const noticeToast = "session-notice"
const updateToast = "update"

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

export function announceUpdate(reload: () => void) {
  toast("blabbrr was updated.", {
    id: updateToast,
    className: "pointer-events-auto",
    classNames: { title: "font-semibold!", description: "text-popover-foreground!" },
    description: "Reload clears unsaved text.",
    duration: Infinity,
    cancel: <Button type="button" variant="outline" onClick={() => toast.dismiss(updateToast)}>Later</Button>,
    action: <Button type="button" onClick={reload}>Reload</Button>,
  })
}

export function AppShell() {
  const session = useSession()
  const username = useSessionState((state) => state.username)

  useEffect(() => {
    session.start()
    return () => session.stop()
  }, [session])

  return <AccountView key={username ?? ""} />
}

function AccountView() {
  const session = useSession()
  const auth = useSessionState((state) => state.auth)
  const offered = useSessionState((state) => state.appearance.offer?.gate === true)
  const dressing = useThemeState().loading !== null
  const [entered, setEntered] = useState(false)
  if (entered && auth !== "open") setEntered(false)
  if (!entered && auth === "open" && !offered && !dressing) setEntered(true)
  const [drafts] = useState(() => createDrafts(session))
  useEffect(() => session.guard(() => drafts.unsent(session.getState().buffers)), [session, drafts])
  switch (auth) {
    case "checking":
    case "outdated":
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
      if (offered) return <AppearanceOffer />
      if (!entered && dressing) return <main className="gate" aria-busy="true" />
      return <SidebarProvider><Chat drafts={drafts} /><AutobrrDialog /></SidebarProvider>
    default:
      return auth satisfies never
  }
}

function AutobrrDialog() {
  const session = useSession()
  const prompt = useSessionState((state) => state.autobrr)
  const dialog = autobrrDialog(prompt)
  const focus = dialogFocus()
  if (!dialog) return null
  return (
    <AlertDialog open onOpenChange={(open) => !open && !dialog.busy && session.answerAutobrr(false)}>
      <AlertDialogContent {...focus} key={dialog.action ?? "done"} data-panel="autobrr">
        <AlertDialogTitle>{dialog.title}</AlertDialogTitle>
        <AlertDialogDescription>{dialog.warning}</AlertDialogDescription>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={dialog.busy}>{dialog.cancel}</AlertDialogCancel>
          {dialog.action && <Button variant="destructive" disabled={dialog.busy} onClick={() => session.answerAutobrr(true)}>{dialog.action}</Button>}
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

function Chat({ drafts }: { readonly drafts: ReturnType<typeof createDrafts> }) {
  const session = useSession()
  const wide = useMediaQuery("(min-width: " + String(layout.wide) + "rem)")
  const roomy = useMediaQuery("(min-width: " + String(layout.roomy) + "rem)")
  const docked = useDocked()
  const peopleButton = useRef<HTMLButtonElement>(null)
  const noHover = useMediaQuery("(hover: none)")
  const touch = !useMediaQuery("(hover: hover) and (pointer: fine)")
  const [panel, setPanel] = useState<Panel>(null)
  const switchingDirect = useRef(false)
  const showPane = useRef<ShowPane>(null)
  const [subject, setSubject] = useState<NetworkId | null>(null)
  const appearance = useSessionState((state) => state.appearance)
  const support = useSessionState((state) => state.support)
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
  const access = useSessionState(uploadAccess)
  const uploading = useSessionState((state) => (state.active === null ? null : (state.uploads.get(state.active) ?? null)))
  const menu = useSessionState(state => state.attachmentMenu)
  const mode = useSessionState(state => state.imageMode)
  const uploads = useMemo(() => ({ access, progress: uploading, mode }), [access, uploading, mode])
  const { members, nicks } = useMembers(buffer, network?.nick ?? "")

  const close = useCallback(() => {
    setPanel((current) => {
      if (current !== panel) return current
      return current !== null && "from" in current && current.from !== undefined ? { kind: "settings", section: current.from } : null
    })
  }, [panel])
  const openSettings = useCallback((section: SettingsSection | null) => setPanel({ kind: "settings", section }), [])
  const openSearch = useCallback((request: SearchRequest) => setPanel({ kind: "search", request }), [])
  const searching = panel?.kind === "search"
  const moveUnread = useCallback((backwards: boolean) => {
    const { networks, buffers, active, preferences } = session.getState()
    const next = unreadTarget(networks, buffers, active, preferences.gatherMuted, backwards)
    setPanel(null)
    if (!next) {
      toast("No other unread conversations.")
      return
    }
    showPane.current?.("chat")
    session.jump(next.room, next.after, true)
  }, [session])
  const operator = useSessionState((state) => state.operatorPrompt)
  const live = useSessionState((state) => state.link === "live")
  const upload = panel === null && !operator ? uploadDialog(uploading, menu) : null
  const autobrr = useSessionState(state => state.autobrr !== null)
  const confirming = upload !== null || autobrr
  const name = buffer === null ? "blabbrr" : placeName(buffer, network === null ? [] : [network])
  const moderation = useModeration(buffer, name, members.byAccount)
  const chatting = panel === null && operator === null && !confirming && !moderation.open

  const travel = useCallback((back: boolean) => {
    if (session.travel(back)) showPane.current?.("chat")
  }, [session])

  useEffect(() => {
    const onButton = (event: MouseEvent) => {
      if (event.button !== 3 && event.button !== 4) return
      event.preventDefault()
      if (chatting && event.type === "mousedown") travel(event.button === 3)
    }
    window.addEventListener("mousedown", onButton)
    window.addEventListener("mouseup", onButton)
    return () => {
      window.removeEventListener("mousedown", onButton)
      window.removeEventListener("mouseup", onButton)
    }
  }, [chatting, travel])

  const showChat = useCallback(() => {
    setPanel(null)
    showPane.current?.("chat")
  }, [])
  const pick = useCallback(
    (id: BufferId) => {
      session.open(id)
      showChat()
    },
    [session, showChat],
  )
  const moveConversation = useCallback((backwards: boolean) => {
    const { networks, buffers, active, preferences } = session.getState()
    const next = conversationTarget(networks, buffers, active, preferences.gatherMuted, readCollapsed(!wide), backwards)
    if (next === null) return
    drafts.keepTyping()
    pick(next)
  }, [drafts, pick, session, wide])

  useEffect(() => {
    const markAllRead = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || !event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return
      if (!chatting || event.defaultPrevented || event.isComposing || layerOpen()) return
      event.preventDefault()
      if (event.repeat) return
      const { networks, buffers, active, preferences } = session.getState()
      session.markAllRead(sidebarFor(networks, buffers, active, preferences.gatherMuted).overview.unread)
    }
    window.addEventListener("keydown", markAllRead, true)
    return () => window.removeEventListener("keydown", markAllRead, true)
  }, [chatting, session])

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.isComposing) return
      const [back, forward] = applePlatform ? ["[", "]"] : ["ArrowLeft", "ArrowRight"]
      if (!event.defaultPrevented && (applePlatform ? event.metaKey && !event.altKey : event.altKey && !event.metaKey) && !event.ctrlKey && !event.shiftKey && (event.key === back || event.key === forward)) {
        event.preventDefault()
        if (chatting) travel(event.key === back)
        return
      }
      if (chatting && !event.defaultPrevented && event.altKey && event.shiftKey && !event.ctrlKey && !event.metaKey && (event.key === "ArrowUp" || event.key === "ArrowDown")) {
        event.preventDefault()
        moveUnread(event.key === "ArrowUp")
        return
      }
      const unclaimed = !event.defaultPrevented && !event.ctrlKey && !event.metaKey
      if (unclaimed && event.altKey && !event.shiftKey && (event.key === "ArrowUp" || event.key === "ArrowDown")) {
        if (!chatting || layerOpen()) return
        event.preventDefault()
        if (!event.repeat) moveConversation(event.key === "ArrowUp")
        return
      }
      if (!(event.ctrlKey || event.metaKey) || event.altKey) return
      const key = event.key.toUpperCase()
      if (event.shiftKey && key !== panelKeys.shortcuts) return
      if (operator || confirming || switchingDirect.current) {
        if (Object.values(panelKeys).some((shortcut) => shortcut === key)) event.preventDefault()
        return
      }
      if (key === panelKeys.jump) {
        event.preventDefault()
        setPanel((current) => (current?.kind === "palette" ? null : { kind: "palette" }))
      } else if (key === panelKeys.search && !searching) {
        event.preventDefault()
        openSearch({ text: "" })
      } else if (key === panelKeys.shortcuts) {
        event.preventDefault()
        setPanel((current) => current?.kind === "shortcuts" ? null : { kind: "shortcuts" })
      } else if (key === panelKeys.settings) {
        event.preventDefault()
        setPanel((current) => (current?.kind === "settings" ? null : { kind: "settings", section: null }))
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [chatting, confirming, moveConversation, moveUnread, openSearch, operator, searching, travel])

  useEffect(() => {
    if (notice === null) {
      toast.dismiss(noticeToast)
      return
    }
    const seen = () => session.dismissNotice()
    toast(notice, { id: noticeToast, duration: layout.sessionNoticeMs, onDismiss: seen, onAutoClose: seen })
  }, [notice, session])

  const jump = useCallback(
    (id: BufferId, message: MessageId) => {
      session.jump(id, message)
      showChat()
    },
    [session, showChat],
  )
  const bufferId = buffer?.id
  const reply = useCallback(
    (message: Message) => {
      if (bufferId !== undefined) {
        drafts.change(bufferId, { replyTo: draftReply(message) })
      }
    },
    [bufferId, drafts],
  )
  const edit = useCallback(
    (pending: Pending) => {
      if (bufferId !== undefined && session.discard(bufferId, pending.tag)) {
        drafts.change(bufferId, { text: pending.text, quote: pending.quote, replyTo: pending.reply ?? null })
      }
    },
    [bufferId, drafts, session],
  )

  const sides = sidePanels({ wide, roomy, channels: docked.channels, people: docked.people, hasMembers: members.state !== "none" })
  const channelsDocked = sides.channels === "Dock"
  const peopleDocked = sides.people === "Dock"
  const mention = useCallback(
    (nick: string) => {
      if (bufferId !== undefined) {
        drafts.mention(bufferId, nick, touch ? "skip" : peopleDocked ? "now" : "onReturn")
      }
      showChat()
    },
    [bufferId, drafts, peopleDocked, showChat, touch],
  )

  const forNick = useCallback((nick: string) => {
    if (bufferId === undefined) return []
    return [nickActions(nick).map(({ command, label, value }) => ({
      label, icon: nickIcons[command], takesFocus: true,
      run: () => {
        if (command === "mention") {
          mention(value)
        } else {
          showChat()
          if (command === "search") openSearch({ text: value })
          else session.command(bufferId, value).catch((error: unknown) => showFailure(error, `Could not run “${label}” for ${nick}.`))
        }
      },
    }))]
  }, [bufferId, mention, openSearch, session, showChat])

  const leave = useCallback((room: Buffer, command: "/part" | "/close") => {
    session.command(room.id, command).catch((error: unknown) => showFailure(error, `Could not close ${room.name}.`))
  }, [session])
  const quietRoom = useCallback((room: BufferId | null) => {
    showPane.current?.("chat")
    setPanel({ kind: "quiet", room })
  }, [])
  const roomSettings = useCallback((id: BufferId) => setPanel({ kind: "channel", buffer: id }), [])
  const deleteRoom = useCallback((id: BufferId) => setPanel({ kind: "delete", buffer: id }), [])
  const showMentions = () => openSearch({ text: "", scope: "mentions" })
  const manageChats = () => {
    session.manageChats()
    setPanel({ kind: "chats" })
  }
  const sidebar = (
    <Sidebar
      overviewSearch={wide ? undefined : scope => (
        <SearchBody embedded request={{ text: "", scope }} scope={buffer} onJump={jump} />
      )}
      onPick={pick}
      onLeave={leave}
      onJump={() => setPanel({ kind: "palette" })}
      onSearch={() => openSearch({ text: "" })}
      onMentions={showMentions}
      onQuiet={quietRoom}
      onConversation={(id, privateChat) => {
        setSubject(id)
        showPane.current?.("chat")
        setPanel({ kind: "conversation", privateChat })
      }}
      onAddNetwork={() => setPanel({ kind: "setup" })}
      onEditNetwork={(id) => {
        setSubject(id)
        setPanel({ kind: "edit" })
      }}
      onRemoveNetwork={(id) => {
        setSubject(id)
        setPanel({ kind: "remove" })
      }}
      onResetOrder={(channelsOf) => setPanel({ kind: "reset", channelsOf })}
      onManageChats={manageChats}
      onChannelSettings={roomSettings}
      onDelete={deleteRoom}
      onAppearance={() => setPanel({ kind: "appearance" })}
      onSettings={() => openSettings(null)}
    />
  )
  const channelSettings = buffer?.kind === "channel" && !buffer.closed ? () => setPanel({ kind: "channel", buffer: buffer.id }) : null
  const location = network === null ? null : networkLocation(network, buffer?.kind === "server", live)
  const followNotification = useEffectEvent(() => {
    if (document.hidden || !session.followNotification()) return
    dismissActionMenus()
    moderation.cancel()
    showChat()
  })
  useEffect(() => {
    const deliver = () => followNotification()
    const unsubscribe = session.subscribe(deliver)
    document.addEventListener("visibilitychange", deliver)
    deliver()
    return () => {
      unsubscribe()
      document.removeEventListener("visibilitychange", deliver)
    }
  }, [session])
  const memberProps = { buffer, members, name, me: network?.nick ?? "", onMention: mention, onAsk: moderation.onAsk }
  const people = memberButton(name, members.list?.length)
  if (panel?.kind === "members" && sides.people !== "Sheet") setPanel(null)
  if (panel?.kind === "topic" && panel.buffer !== bufferId) setPanel(null)
  const hidePeople = () => {
    docked.toggle("people")
    requestAnimationFrame(() => {
      if (document.activeElement === null || document.activeElement === document.body) {
        peopleButton.current?.focus()
      }
    })
  }

  const writing = content.kind === "conversation" && buffer !== null ? composerPanel(buffer, network, "", false, uploads) : null
  const takesFiles = writing?.kind === "write" && !writing.server
  const stage = (
    <main
      className="stage"
      onDragOver={(event) => {
        if (!event.dataTransfer.types.includes("Files")) return
        event.preventDefault()
        event.dataTransfer.dropEffect = takesFiles ? "copy" : "none"
      }}
      onDrop={(event) => {
        const files = [...event.dataTransfer.files]
        if (files.length === 0) return
        event.preventDefault()
        if (takesFiles && buffer !== null) void drafts.attach(buffer.id, files)
      }}
    >
      <header className="stage-head">
        {wide ? (
          <IconAction label={channelsDocked ? "Hide the channel list" : "Show the channel list"} onClick={() => docked.toggle("channels")}>
            {channelsDocked ? <PanelLeftClose aria-hidden /> : <PanelLeftOpen aria-hidden />}
            {!channelsDocked && mentions > 0 && <span className="dot" aria-label={`${mentions} mentions`} />}
          </IconAction>
        ) : (
          <PhoneMenu onOpen={started => showPane.current?.("start", started)} />
        )}
        <div className="stage-title">
          <h1>{name}</h1>
          {network !== null && location !== null && (
            <p data-phase={network.phase}>
              <span className="stage-where">
                {location.where}
                {location.note !== "" && <span className="stage-phase"> is {location.note}</span>}
              </span>
              {buffer !== null && (
                <TopicLine
                  key={buffer.id}
                  buffer={buffer}
                  place={name}
                  open={panel?.kind === "topic" && panel.buffer === buffer.id}
                  onOpenChange={(open) => setPanel(open ? { kind: "topic", buffer: buffer.id } : null)}
                  onSettings={channelSettings ?? undefined}
                />
              )}
            </p>
          )}
        </div>
        {sides.people !== "Absent" && (
          <IconAction
            ref={peopleButton}
            label={peopleDocked ? people.hide : people.show}
            size="sm"
            className="head-people h-9"
            data-pane-toggle=""
            aria-busy={members.state === "loading"}
            onClick={(event) => (sides.people === "Pane" ? showPane.current?.("end", event.timeStamp) : sides.people === "Sheet" ? setPanel({ kind: "members" }) : docked.toggle("people"))}
          >
            <Users aria-hidden />
            <span aria-hidden>{people.count}</span>
          </IconAction>
        )}
        <IconAction label={toolLabels.search} keys={keys(panelKeys.search)} onClick={() => openSearch({ text: "" })}>
          <Search aria-hidden />
        </IconAction>
        <IconAction label="Show mentions of you" onClick={showMentions}>
          <AtSign aria-hidden />
          {mentions > 0 && <span className="dot" aria-hidden />}
        </IconAction>
        {buffer?.kind === "query" && !buffer.closed && (
          <IconAction label={closePrivateChat} onClick={() => leave(buffer, "/close")}>
            <X aria-hidden />
          </IconAction>
        )}
      </header>
      {banner !== null && <p className="banner" role="status">{banner}</p>}
      {content.kind === "conversation" && buffer !== null && timeline !== null ? (
        <>
          <TimelineView noHover={noHover} hasBanner={banner !== null} key={buffer.id} buffer={buffer} name={name} timeline={timeline} nick={network?.nick ?? ""} nicks={nicks} onReply={reply} onEdit={edit} />
          <Composer drafts={drafts} members={members} key={`composer-${buffer.id}`} buffer={buffer} network={network} timeline={timeline} uploads={uploads} onSetupUploads={() => openSettings("uploads")} />
        </>
      ) : content.kind === "welcome" ? (
        <section className="welcome">
          <h2>{content.title}</h2>
          <p>{trackerWording.welcome}</p>
          <Button type="button" onClick={() => setPanel({ kind: "setup" })}>
            {content.action}
          </Button>
        </section>
      ) : (
        <div className="stage-blank" aria-busy={content.kind === "waiting"} />
      )}
    </main>
  )

  const app = (
    <div className="app" style={columns as React.CSSProperties} data-wide={wide ? "" : undefined} data-channels={channelsDocked ? "" : undefined} data-people={peopleDocked ? "" : undefined}>
      {wide ? (
        <>
          {channelsDocked && sidebar}
          {stage}
          {peopleDocked && (
            <aside className="people-dock" data-panel="members" aria-label={`People in ${name}`}>
              <MembersList key={buffer?.id ?? 0} {...memberProps} closeLabel={people.hide} onClose={hidePeople} />
            </aside>
          )}
        </>
      ) : (
        <Panes
          ref={showPane}
          returnTarget={drafts.takeFocus}
          start={sidebar}
          startLabel="Networks and channels"
          end={sides.people !== "Pane" ? null : <MembersList key={buffer?.id ?? 0} {...memberProps} onClose={() => showPane.current?.("chat")} />}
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
        onUnread={() => moveUnread(false)}
        onQuiet={() => setPanel({ kind: "quiet", room: null })}
        onManageChats={manageChats}
        onShortcuts={() => setPanel({ kind: "shortcuts" })}
        onAddNetwork={() => setPanel({ kind: "setup" })}
        onAppearance={() => setPanel({ kind: "appearance" })}
        onSettings={openSettings}
        onChannelSettings={channelSettings}
        docking={sides.docking && { ...sides.docking, toggle: docked.toggle }}
      />
      {panel?.kind === "quiet" && <QuietDialog room={panel.room} onClose={close} />}
      <Shortcuts open={panel?.kind === "shortcuts"} onClose={close} />
      <SearchDialog request={panel?.kind === "search" ? panel.request : null} scope={buffer} onClose={close} onJump={jump} />
      <SetupDialog open={panel?.kind === "setup"} onClose={close} switching={switchingDirect} />
      {panel?.kind === "conversation" && subjectStatus && (
        <ConversationDialog network={subjectStatus} privateChat={panel.privateChat} onClose={close} />
      )}
      {operator && <OperatorDialog prompt={operator} />}
      {upload && buffer && (
        <AlertDialog key={`upload-${upload.id}`} open onOpenChange={open => !open && (menu ? session.attachmentMenu(false) : session.answerUpload(buffer.id, upload.id, false))}>
          <AlertDialogContent data-panel="upload" {...dialogFocus(() => touch ? null : drafts.input.current)}>
            <AlertDialogTitle>{upload.title}</AlertDialogTitle>
            <AlertDialogDescription>{upload.warning}</AlertDialogDescription>
            {upload.details.map(({ label, value }) => (
              <div key={label} className="flex gap-3 text-sm">
                <p className={upload.details.length === 3 ? "w-28 shrink-0 font-medium" : "shrink-0 font-medium"}>{label}</p>
                <p className="min-w-0 flex-1 text-muted-foreground" dir="ltr">{value}</p>
              </div>
            ))}
            {upload.routes.map(({ name, detail, selected, address }, index) => (
              <Button key={index} className="h-auto min-w-0 flex-col items-start gap-0 py-3 text-left whitespace-normal wrap-anywhere" variant="outline" type="button" onClick={() => session.answerUpload(buffer.id, upload.id, index)}>
                <span className="flex w-full items-center gap-2">
                  <span>{name}</span>
                  {selected && <span className="flex items-center gap-1 text-primary"><Check aria-hidden />{selected}</span>}
                </span>
                <span className="pl-4 text-xs font-normal text-muted-foreground">{detail}</span>
                {address && <span className="pl-4 text-xs font-normal text-muted-foreground">{address}</span>}
              </Button>
            ))}
            {upload.choices.length > 0 && (
              <div className="grid gap-2">
                {upload.choices.map(({ mode, label }) => (
                  <Button key={mode} type="button" variant={!menu && mode === "optimized" ? "default" : "outline"} onClick={() => menu ? session.imageMode(mode) : session.answerUpload(buffer.id, upload.id, mode)}>{label}</Button>
                ))}
              </div>
            )}
            <AlertDialogFooter>
              <AlertDialogCancel>{upload.cancel}</AlertDialogCancel>
              {upload.original && <Button type="button" variant="outline" onClick={() => session.answerUpload(buffer.id, upload.id, "original")}>{upload.original}</Button>}
              {upload.action && <Button type="button" onClick={() => {
                if (menu) {
                  session.attachmentMenu(false)
                  drafts.picker.current?.click()
                } else session.answerUpload(buffer.id, upload.id, true)
              }}>{upload.action}</Button>}
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
      <NetworkEditor open={panel?.kind === "edit" && subjectStatus !== null} network={subject} name={subjectStatus?.name ?? ""} onClose={close} />
      <RemoveNetwork open={panel?.kind === "remove" && subjectStatus !== null} network={subjectStatus} onClose={close} />
      <ResetOrder open={panel?.kind === "reset"} channelsOf={panel?.kind === "reset" ? panel.channelsOf : null} onClose={close} />
      <ManageChats open={panel?.kind === "chats"} drafts={drafts} onClose={close} />
      <DeleteConversation room={panel?.kind === "delete" ? panel.buffer : null} onClose={close} />
      <ThemePicker open={panel?.kind === "appearance"} side={wide ? "right" : "bottom"} touch={touch} scopeOf={(theme) => quickScope(catalog, { appearance, support }, theme)} onClose={close} />
      <Settings
        open={panel?.kind === "settings" && !autobrr}
        section={panel?.kind === "settings" ? panel.section : null}
        onClose={close}
        onJump={jump}
        onThemes={() => setPanel({ kind: "appearance", from: "appearance" })}
        onQuiet={() => setPanel({ kind: "quiet", room: null, from: "notifications" })}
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
      <MembersPanel returnTarget={drafts.takeFocus} {...memberProps} open={sides.people === "Sheet" && panel?.kind === "members"} onClose={close} />
      {moderation.dialog}
    </div>
  )
  return <NickActions value={forNick}>{app}</NickActions>
}
