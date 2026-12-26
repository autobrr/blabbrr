import { useInfiniteQuery, type InfiniteData } from "@tanstack/react-query"
import { AtSign, CheckCheck, Globe, Hash, Search, X } from "lucide-react"
import { Fragment, useEffect, useId, useRef, useState, type CSSProperties, type KeyboardEvent } from "react"

import { appendSearchFilter, searchCleanupRunning, searchHistory, searchPage, groupLabels, searchTips, searchKeys, searchPanel, highlight, layout, searchPlan, type SearchScope, toolLabels } from "@/core/presentation"
import type { Buffer, BufferId, Message, MessageId } from "@/protocol"

import { clockTime, dayLabel, filterDate, NetworkMark, nickHue, noAutofill, Panel, placeName, stored, useDebounced, useLookups, useMediaQuery, useSession, useSessionState } from "../kit"
import { Button, DialogClose, Kbd, ToggleGroup, ToggleGroupItem } from "../primitives"

export type SearchRequest = { readonly text: string; readonly scope?: SearchScope }

type Props = {
  readonly request: SearchRequest | null
  readonly scope: Buffer | null
  readonly onClose: () => void
  readonly onJump: (buffer: BufferId, message: MessageId) => void
}

const lastPlace = stored<"here" | "everywhere">("snug.search.place", (value) => (value === "here" ? "here" : "everywhere"), "everywhere")

export function SearchDialog({ request, scope, onClose, onJump }: Props) {
  return (
    <Panel open={request !== null} onClose={onClose} name="search" title={toolLabels.search}>
      {request !== null && <SearchBody request={request} scope={scope} onJump={onJump} />}
    </Panel>
  )
}

type Day = { readonly label: string; readonly hits: ReadonlyArray<{ readonly hit: Message; readonly index: number }> }

function byDay(hits: readonly Message[], now: number): Day[] {
  const days: Array<{ label: string; hits: Array<{ hit: Message; index: number }> }> = []
  hits.forEach((hit, index) => {
    const label = dayLabel(hit.ts, now)
    const last = days.at(-1)
    if (last?.label === label) {
      last.hits.push({ hit, index })
    } else {
      days.push({ label, hits: [{ hit, index }] })
    }
  })
  return days
}

export function SearchBody({ request, scope, onJump, embedded = false }: {
  request: SearchRequest
  scope: Buffer | null
  onJump: Props["onJump"]
  embedded?: boolean
}) {
  const lookups = useLookups()
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  const marked = useSessionState((state) => state.preferences.networkIcons)
  const session = useSession()
  const marking = useSessionState((state) => state.markingMentions)
  const fine = useMediaQuery("(hover: hover) and (pointer: fine)")
  const room = scope?.id ?? null
  const [where, setWhere] = useState<SearchScope>(() => searchPlan("", room, request.scope ?? lastPlace.read()).where)
  const [text, setText] = useState(request.text)
  const [cursor, setCursor] = useState<MessageId | null>(null)
  const revision = useRef(0)
  const edit = (value: string) => {
    revision.current++
    setText(value)
    setCursor(null)
  }
  const [now] = useState(() => Date.now())
  const listId = useId()
  const hintId = useId()
  const input = useRef<HTMLInputElement>(null)
  const resumeTyping = () => {
    if (fine) input.current?.focus({ preventScroll: true })
  }
  const results = useRef<HTMLDivElement>(null)
  const [visible, setVisible] = useState(!embedded)
  useEffect(() => {
    const field = input.current
    if (!embedded || !field) return
    const watch = new IntersectionObserver(entries => {
      setVisible(entries.some(entry => entry.intersectionRatio >= 0.5))
    }, { threshold: 0.5 })
    watch.observe(field)
    return () => watch.disconnect()
  }, [embedded])
  const settled = useDebounced(text.trim(), layout.searchDelayMs)
  const plan = searchPlan(settled, room, where)
  const { places, asked, inside } = plan
  const here = scope === null ? "" : placeName(scope, networks)

  const versions = searchHistory(buffers, inside)
  const history = { versions, key: JSON.stringify(versions) }
  const search = useInfiniteQuery({
    queryKey: ["search", asked, inside],
    queryFn: async ({ pageParam, signal, client, queryKey }) => {
      const started = revision.current
      const cached = client.getQueryData<InfiniteData<{ reads: number }>>(queryKey)
      const refreshReads = cached?.pages[pageParam.index]?.reads
      let reads = 0
      const page = await searchPage(pageParam.before, before => {
        reads++
        return lookups.search(asked, inside, before, signal, Intl.DateTimeFormat().resolvedOptions().timeZone)
      }, () => session.getState().buffers, () => signal.aborted || started !== revision.current, refreshReads)
      return { ...page, reads, history: pageParam.index === 0 ? history : undefined }
    },
    initialPageParam: { before: null as MessageId | null, index: 0 },
    getNextPageParam: (last, pages) => last.next === undefined ? null : { before: last.next, index: pages.length },
    enabled: visible && asked !== "",
    placeholderData: data => data?.pages[0]?.history?.key === history.key ? data : undefined,
    staleTime: query => !embedded && query.state.data?.pages[0]?.history?.key === history.key ? 5_000 : 0,
    retry: false,
  })

  const pages = asked === "" ? [] : (search.data?.pages ?? [])
  const listed = new Set(buffers.map(buffer => buffer.id))
  const hits = pages.flatMap((page) => page.hits.filter(hit => listed.has(hit.buffer)))
  const first = pages[0]
  const terms = first?.query.terms ?? []
  const words = first?.query.words ?? []
  const { tabs, placeholder, chips, showPlace, body, unread, unreadLabel, markMentions } = searchPanel(plan, here, scope?.kind === "channel", buffers, filterDate, {
    hits,
    failed: search.isError,
    count: first === undefined ? null : hits.length,
    empty: first?.empty ?? false,
    more: search.hasNextPage,
    loadingMore: search.isFetchingNextPage,
    query: first?.query ?? null,
  }, marking)
  const label = embedded && where === "mentions" ? toolLabels.searchMentions : toolLabels.search
  const placesShown = embedded ? tabs.filter(tab => tab.place !== "mentions") : tabs
  const unreadIds = new Set(unread)
  const names = new Map(buffers.map((buffer) => [buffer.id, placeName(buffer, networks)]))
  const placeMark = (id: BufferId) => {
    if (!marked) return undefined
    const buffer = buffers.find((b) => b.id === id)
    const network = buffer && networks.find((n) => n.id === buffer.network)
    return network && <NetworkMark network={network} />
  }
  const active = Math.max(0, hits.findIndex(hit => hit.id === cursor))
  const stale = text.trim() !== settled || search.isPlaceholderData
  const busy = asked !== "" && (search.isFetching || stale)
  const selected = body.kind === "hits" && !stale ? hits[active] : undefined
  if (selected && selected.id !== cursor) setCursor(selected.id)

  const { refetch } = search
  const refresh = visible && first !== undefined && first.history?.key !== history.key && !busy && !search.isError
  useEffect(() => {
    if (!refresh) return
    let cancelled = false
    const check = async () => {
      const running = await searchCleanupRunning(lookups.cleanupStatus)
      if (cancelled) return
      if (running) timer = setTimeout(() => void check(), layout.searchRefreshMs)
      else void refetch()
    }
    let timer = setTimeout(() => void check(), layout.searchRefreshMs)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [refresh, history.key, refetch, lookups])

  useEffect(() => {
    if (selected !== undefined) {
      results.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" })
    }
  }, [active, selected])

  const choose = (next: SearchScope) => {
    setWhere(next)
    setCursor(null)
    if (next !== "mentions") {
      lastPlace.write(next)
    }
  }

  const canOpen = (hit: Message) => !stale && first?.history?.versions[hit.buffer] === history.versions[hit.buffer]
  const pick = (hit: Message) => {
    if (canOpen(hit)) onJump(hit.buffer, hit.id)
  }

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing) return
    if (!embedded && event.key === "Tab") {
      event.preventDefault()
      event.stopPropagation()
      const step = event.shiftKey ? -1 : 1
      choose(searchPlan("", room, where, step).where)
    } else if (selected === undefined) {
      if (!busy && body.kind === "message" && body.action?.kind === "continue" && (event.key === "Enter" || event.key === "ArrowDown")) {
        event.preventDefault()
        void search.fetchNextPage()
      }
      return
    } else if (event.key === "ArrowDown") {
      event.preventDefault()
      if (active >= hits.length - 1 && search.hasNextPage && !busy) {
        void search.fetchNextPage()
      }
      setCursor(hits[active + 1]?.id ?? selected.id)
    } else if (event.key === "ArrowUp") {
      event.preventDefault()
      setCursor(hits[active - 1]?.id ?? selected.id)
    } else if (event.key === "Enter") {
      event.preventDefault()
      pick(selected)
    }
  }

  return (
    <>
      <header className="sheet-head search-head">
        <Search size={18} aria-hidden />
        <input
          {...noAutofill}
          type="text"
          ref={input}
          role="searchbox"
          className="search-input"
          value={text}
          placeholder={embedded ? label : placeholder}
          aria-label={label}
          aria-controls={listId}
          aria-describedby={hintId}
          aria-activedescendant={selected === undefined ? undefined : `${listId}-${selected.id}`}
          enterKeyHint="search"
          onChange={(event) => edit(event.target.value)}
          onKeyDown={onKeyDown}
        />
        {embedded ? text !== "" && (
          <Button type="button" variant="ghost" size="icon" aria-label="Clear search" onClick={() => edit("")}>
            <X aria-hidden />
          </Button>
        ) : (
          <DialogClose asChild>
            <Button type="button" variant="ghost" size="icon" aria-label="Close search">
              <X aria-hidden />
            </Button>
          </DialogClose>
        )}
      </header>
      <div className="search-scope" data-busy={busy ? "" : undefined}>
        {(!embedded || where !== "mentions") && (
          <ToggleGroup
            type="single"
            className="search-places"
            aria-label={groupLabels.scope}
            value={where}
            onValueChange={(next) => {
              if (places.includes(next as SearchScope)) {
                choose(next as SearchScope)
              }
            }}
          >
            {placesShown.map((tab) => {
              const Icon = { hash: Hash, search: Search, globe: Globe, at: AtSign }[tab.icon]
              return (
                <ToggleGroupItem key={tab.place} value={tab.place} className="search-place shrink @max-[25rem]:px-1" onClick={resumeTyping}>
                  <Icon aria-hidden />
                  <span className="truncate">{tab.label}</span>
                  {tab.count > 0 && <span className="search-count">{tab.count}</span>}
                </ToggleGroupItem>
              )
            })}
          </ToggleGroup>
        )}
        <p id={hintId} className={markMentions || embedded ? "sr-only" : "search-switch"} aria-live="polite">
          <span className="sr-only">Searching {where === "here" ? here : where === "everywhere" ? "everywhere" : "your mentions"}. </span>
          {fine && !embedded && (
            <>
              <Kbd>Tab</Kbd> <span aria-hidden>switches</span>
              <span className="sr-only">Tab switches where to search.</span>
            </>
          )}
        </p>
        {markMentions && (
          <Button className="search-mark" type="button" variant="ghost" title={markMentions.label} aria-label={markMentions.label} disabled={markMentions.disabled} onClick={() => {
            resumeTyping()
            session.markMentionsRead()
          }}>
            <CheckCheck aria-hidden />
            <span>{markMentions.label}</span>
          </Button>
        )}
        {chips.length > 0 && (
          <div className="search-chips">
            {chips.map((chip) => (
              <span key={chip} className="chip">
                {chip}
              </span>
            ))}
          </div>
        )}
      </div>
      <div className="search-results" ref={results}>
        {body.kind === "tips" ? (
          <div className="search-tips">
            <p>{body.text}</p>
            <div className="search-filters" style={{ "--tip-width": `${String(layout.searchTipMin)}rem` } as CSSProperties}>
              {searchTips.map((tip) => (
                <button key={tip.example} type="button" className="search-filter" onClick={() => {
                  edit(appendSearchFilter(text, tip.example))
                  resumeTyping()
                }}>
                  <code>{tip.example}</code>
                  <span>{tip.meaning}</span>
                </button>
              ))}
            </div>
          </div>
        ) : body.kind === "message" ? (
          <div className="search-message" role={body.action?.kind === "retry" ? "alert" : "status"}>
            <p>{body.text}</p>
            {body.action !== undefined && (
              <Button type="button" variant="outline" disabled={stale || (body.action.kind === "continue" && busy)} onClick={() => {
                resumeTyping()
                if (body.action?.kind === "expand") choose("everywhere")
                else if (body.action?.kind === "continue") void search.fetchNextPage()
                else void search.refetch()
              }}>
                {body.action.label}
                {body.action.kind === "expand" && fine && <Kbd>Tab</Kbd>}
              </Button>
            )}
          </div>
        ) : (
          <>
            <div id={listId} role="listbox" aria-label="Results">
              {byDay(hits, now).map((day) => (
                <div key={day.label} role="group" aria-label={day.label} className="hit-day">
                  <p className="hit-day-label" aria-hidden>
                    {day.label}
                  </p>
                  {day.hits.map(({ hit, index }) => (
                    <div
                      key={hit.id}
                      id={`${listId}-${hit.id}`}
                      role="option"
                      aria-selected={index === active && !stale}
                      aria-disabled={!canOpen(hit)}
                      data-index={index}
                      className="hit"
                      onPointerMove={stale ? undefined : () => setCursor(hit.id)}
                      onClick={stale ? undefined : () => pick(hit)}
                    >
                      <p className="hit-meta">
                        <span className="hit-nick" style={{ "--hue": nickHue(hit.nick) } as CSSProperties}>
                          {hit.nick}
                        </span>
                        {showPlace && placeMark(hit.buffer)}
                        {showPlace && <span className="hit-place">{names.get(hit.buffer) ?? "another channel"}</span>}
                        <time dateTime={new Date(hit.ts).toISOString()}>{clockTime(hit.ts)}</time>
                        {unreadIds.has(hit.id) && <span className="badge badge-mention hit-unread">{unreadLabel}</span>}
                      </p>
                      <p className="hit-text">{highlight(hit.text, terms, words).map((segment, part) => (segment.hit ? <mark key={part}>{segment.text}</mark> : segment.text))}</p>
                    </div>
                  ))}
                </div>
              ))}
            </div>
            {body.button !== null && (
              <Button type="button" variant="ghost" className="more" disabled={busy} onClick={() => void search.fetchNextPage()}>
                {body.button}
              </Button>
            )}
          </>
        )}
      </div>
      {fine && !embedded && (
        <p className="search-keys">
          {searchKeys.map(({ keys, meaning }) => (
            <Fragment key={meaning}>
              {keys.map((key) => <Kbd key={key}>{key}</Kbd>)}
              <span>{meaning}</span>
            </Fragment>
          ))}
        </p>
      )}
    </>
  )
}
