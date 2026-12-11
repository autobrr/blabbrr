import { useVirtualizer } from "@tanstack/react-virtual"
import { AtSign, Ban, LogOut, MicOff, Mic, Search, ShieldMinus, ShieldPlus, VolumeX, X, type LucideIcon } from "lucide-react"
import { useDeferredValue, useEffect, useId, useMemo, useRef, useState, type CSSProperties } from "react"

import { rosterView, sameNick, type RosterView } from "@/core/roster"
import type { Buffer, BufferId, Member, ModerationKind } from "@/protocol"

import { ActionMenu, ActionMenuButton, IconAction, nickHue, noAutofill, plural, RoleSymbol, showFailure, useMediaQuery, useSession, type Actions } from "../kit"
import { Button, Sheet, SheetContent, SheetTitle, toast, useReturnFocus } from "../primitives"
import { useMembers } from "./members"
import { ModerateDialog, type Asking } from "./ModerateDialog"
import { movesFor, type Move } from "@/core/presentation"

type Props = {
  readonly open: boolean
  readonly onClose: () => void
  readonly buffer: Buffer | null
  readonly name: string
  readonly me: string
  readonly onMention: (nick: string) => void
}

const findFrom = 12
const overscan = 15
const fine = { heading: 36, member: 40 } as const
const coarse = { heading: 40, member: 44 } as const

type Row = { readonly kind: "heading"; readonly key: string; readonly title: string; readonly count: number } | { readonly kind: "member"; readonly key: string; readonly member: Member }

function rowsOf(view: RosterView): Row[] {
  return view.groups.flatMap((group): Row[] => [
    { kind: "heading", key: `group-${group.role ?? "none"}`, title: group.title, count: group.members.length },
    ...group.members.map((member): Row => ({ kind: "member", key: `member-${member.nick}`, member })),
  ])
}

export function MembersPanel({ open, onClose, buffer, name, me, onMention }: Props) {
  const focus = useReturnFocus()
  return (
    <Sheet open={open} onOpenChange={(next) => !next && onClose()}>
      <SheetContent {...focus} side="right" showCloseButton={false} data-panel="members" aria-describedby={undefined} className="w-[min(20rem,100vw)] gap-0 p-0 sm:max-w-none">
        <SheetTitle className="sr-only">People in {name}</SheetTitle>
        <MembersList key={buffer?.id ?? 0} buffer={buffer} name={name} me={me} onClose={onClose} onMention={onMention} />
      </SheetContent>
    </Sheet>
  )
}

const icons: Record<Move["kind"], LucideIcon> = { op: ShieldPlus, deop: ShieldMinus, voice: Mic, devoice: MicOff, quiet: VolumeX, kick: LogOut, ban: Ban }

function useMemberActions(buffer: BufferId | null, may: readonly ModerationKind[], mine: Member["role"], onMention: (nick: string) => void, ask: (asking: Asking) => void) {
  const session = useSession()
  const quick = (move: Move, member: Member) => {
    if (buffer === null) {
      return
    }
    session.moderate(buffer, { kind: move.kind, nick: member.nick }).then(
      (result) => result.note !== undefined && toast(result.note),
      (error: unknown) => showFailure(error, `${move.label} for ${member.nick} did not work.`),
    )
  }
  return (member: Member): { readonly all: Actions; readonly moves: Actions } => {
    const moves = movesFor(may, mine, member).map((group) =>
      group.map((move) => ({
        label: move.label,
        icon: icons[move.kind],
        destructive: move.asks,
        opensDialog: move.asks,
        run: move.asks ? () => ask({ kind: move.kind, member }) : () => quick(move, member),
      })),
    )
    return { all: [[{ label: "Mention", icon: AtSign, run: () => onMention(member.nick) }], ...moves], moves }
  }
}

export function MembersList({ buffer, name, me, closeLabel = "Close", onClose, onMention }: Omit<Props, "open"> & { readonly closeLabel?: string }) {
  const members = useMembers(buffer)
  const [asking, setAsking] = useState<Asking | null>(null)
  const mine = members.list?.find((member) => sameNick(member.nick, me))?.role
  const actionsFor = useMemberActions(buffer?.id ?? null, members.may, mine, onMention, setAsking)
  const [query, setQuery] = useState("")
  const deferred = useDeferredValue(query)
  const headingId = useId()
  const list = members.list
  const view = useMemo(() => rosterView(list ?? [], deferred), [list, deferred])
  const rows = useMemo(() => rowsOf(view), [view])
  const finding = (list?.length ?? 0) > findFrom
  const sizes = useMediaQuery("(pointer: coarse)") ? coarse : fine
  const scroller = useRef<HTMLDivElement>(null)
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scroller.current,
    estimateSize: (index) => (rows[index]?.kind === "heading" ? sizes.heading : sizes.member),
    getItemKey: (index) => rows[index]?.key ?? index,
    overscan,
    paddingEnd: 12,
  })
  useEffect(() => {
    virtualizer.measure()
  }, [virtualizer, sizes])

  return (
    <>
      <header className="sheet-head">
        {finding ? (
          <>
            <Search size={18} aria-hidden />
            <input
              {...noAutofill}
              type="text"
              role="searchbox"
              className="search-input"
              value={query}
              placeholder="Find someone"
              aria-label={`Find someone in ${name}`}
              enterKeyHint="search"
              onChange={(event) => setQuery(event.target.value)}
            />
          </>
        ) : (
          <p className="sheet-title" aria-hidden>
            {name}
          </p>
        )}
        <IconAction label={closeLabel} onClick={onClose}>
          <X aria-hidden />
        </IconAction>
      </header>
      <p id={headingId} className="members-total" role="status">
        {members.state === "ready" && (view.shown === view.total ? plural(view.total, "person", "people") + " here" : `${view.shown} of ${plural(view.total, "person", "people")}`)}
      </p>
      <div ref={scroller} className="sheet-body members" aria-busy={members.state === "loading"} aria-labelledby={headingId}>
        {members.state === "failed" && (
          <div className="search-message" role="alert">
            <p>The member list did not load.</p>
            <Button type="button" variant="outline" onClick={members.retry}>
              Try again
            </Button>
          </div>
        )}
        {members.state === "ready" && view.total === 0 && <p className="search-message">blabbrr is not in {name} right now, so nobody is listed.</p>}
        {members.state === "ready" && view.total > 0 && view.shown === 0 && <p className="search-message">Nobody here has “{deferred.trim()}” in their name.</p>}
        {rows.length > 0 && (
          <div className="members-list" style={{ blockSize: `${virtualizer.getTotalSize()}px` }}>
            {virtualizer.getVirtualItems().map((item) => {
              const row = rows[item.index]
              if (row === undefined) {
                return null
              }
              const place = { transform: `translateY(${item.start}px)`, blockSize: `${item.size}px` }
              if (row.kind === "heading") {
                return (
                  <h3 key={item.key} className="members-row members-heading" style={place} aria-label={`${row.title}, ${row.count}`}>
                    <span aria-hidden>{row.title}</span>
                    <span className="members-count" aria-hidden>
                      {row.count}
                    </span>
                  </h3>
                )
              }
              const nick = (
                <>
                  <RoleSymbol role={row.member.role} />
                  <span className="member-nick" style={{ "--hue": nickHue(row.member.nick) } as CSSProperties}>
                    {row.member.nick}
                  </span>
                </>
              )
              if (sameNick(row.member.nick, me)) {
                return (
                  <div key={item.key} className="members-row" style={place}>
                    <div className="member" data-self="">
                      {nick}
                      <span className="member-you">you</span>
                    </div>
                  </div>
                )
              }
              const member = row.member
              const actions = actionsFor(member)
              const moderates = actions.moves.some((group) => group.length > 0)
              return (
                <div key={item.key} className="members-row" style={place} data-menu={moderates ? "" : undefined}>
                  <ActionMenu actions={actions.all}>
                    <button type="button" className="member" title={`Mention ${member.nick}`} onClick={() => onMention(member.nick)}>
                      {nick}
                    </button>
                  </ActionMenu>
                  {moderates && <ActionMenuButton actions={actions.moves} label={`Moderate ${member.nick}`} className="member-menu" />}
                </div>
              )
            })}
          </div>
        )}
      </div>
      {buffer !== null && <ModerateDialog asking={asking} buffer={buffer.id} channel={name} byAccount={members.byAccount} onClose={() => setAsking(null)} />}
    </>
  )
}
