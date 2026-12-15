import { useInfiniteQuery } from "@tanstack/react-query"
import { AtSign, Globe, Hash, Search, X } from "lucide-react"
import { Fragment, useEffect, useId, useRef, useState, type CSSProperties, type KeyboardEvent } from "react"

import { appendSearchFilter, searchPage, groupLabels, searchTips, searchKeys, mentionCount, searchPanel, highlight, layout, searchPlan, type SearchScope } from "@/core/presentation"
import type { Buffer, BufferId, Message, MessageId } from "@/protocol"

import { clockTime, dayLabel, filterDate, nickHue, noAutofill, Panel, placeName, stored, useDebounced, useLookups, useMediaQuery, useSessionState } from "../kit"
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
    <Panel open={request !== null} onClose={onClose} name="search" title="Search history">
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

function SearchBody({ request, scope, onJump }: { request: SearchRequest; scope: Buffer | null; onJump: Props["onJump"] }) {
  const lookups = useLookups()
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  const waiting = useSessionState((state) => mentionCount(state.buffers))
  const fine = useMediaQuery("(hover: hover) and (pointer: fine)")
  const room = scope?.id ?? null
  const [where, setWhere] = useState<SearchScope>(() => searchPlan("", room, request.scope ?? lastPlace.read()).where)
  const [text, setText] = useState(request.text)
  const [cursor, setCursor] = useState(0)
  const revision = useRef(0)
  const edit = (value: string) => {
    revision.current++
    setText(value)
    setCursor(0)
  }
  const [now] = useState(() => Date.now())
  const listId = useId()
  const hintId = useId()
  const input = useRef<HTMLInputElement>(null)
  const resumeTyping = () => {
    if (fine) input.current?.focus({ preventScroll: true })
  }
  const results = useRef<HTMLDivElement>(null)
  const settled = useDebounced(text.trim(), layout.searchDelayMs)
  const plan = searchPlan(settled, room, where)
  const { places, asked, inside } = plan
  const here = scope === null ? "" : placeName(scope, networks)

  const history = buffers.filter(buffer => buffer.historyVersion && (inside === null || inside === buffer.id))
    .map(buffer => [buffer.id, buffer.historyVersion].join("/")).sort().join(",")
  const search = useInfiniteQuery({
    queryKey: ["search", asked, inside, history],
    queryFn: ({ pageParam, signal }) => {
      const started = revision.current
      return searchPage(pageParam, before => lookups.search(asked, inside, before, signal), () => signal.aborted || started !== revision.current)
    },
    initialPageParam: null as MessageId | null,
    getNextPageParam: (last) => last.next ?? null,
    enabled: asked !== "",
    placeholderData: (data, previous) => previous?.queryKey[3] === history ? data : undefined,
    staleTime: 5_000,
    retry: false,
  })

  const pages = asked === "" ? [] : (search.data?.pages ?? [])
  const hits = pages.flatMap((page) => page.hits)
  const first = pages[0]
  const terms = first?.query.terms ?? []
  const words = first?.query.words ?? []
  const { tabs, placeholder, chips, showPlace, body } = searchPanel(plan, here, scope?.kind === "channel", waiting, filterDate, {
    failed: search.isError,
    count: first === undefined ? null : hits.length,
    empty: first?.empty ?? false,
    more: search.hasNextPage,
    loadingMore: search.isFetchingNextPage,
    query: first?.query ?? null,
  })
  const names = new Map(buffers.map((buffer) => [buffer.id, placeName(buffer, networks)]))
  const active = Math.min(cursor, Math.max(hits.length - 1, 0))
  const busy = asked !== "" && (search.isFetching || text.trim() !== settled)
  const stale = text.trim() !== settled || search.isPlaceholderData
  const selected = body.kind === "hits" && !stale ? hits[active] : undefined

  useEffect(() => {
    if (selected !== undefined) {
      results.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" })
    }
  }, [active, selected])

  const choose = (next: SearchScope) => {
    setWhere(next)
    setCursor(0)
    if (next !== "mentions") {
      lastPlace.write(next)
    }
  }

  const pick = (hit: Message) => onJump(hit.buffer, hit.id)

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing) return
    if (event.key === "Tab") {
      event.preventDefault()
      event.stopPropagation()
      const step = event.shiftKey ? -1 : 1
      choose(searchPlan("", room, where, step).where)
    } else if (selected === undefined) {
      if (!stale && body.kind === "message" && body.action?.kind === "continue" && (event.key === "Enter" || event.key === "ArrowDown")) {
        event.preventDefault()
        void search.fetchNextPage()
      }
      return
    } else if (event.key === "ArrowDown") {
      event.preventDefault()
      if (active >= hits.length - 1 && search.hasNextPage && !search.isFetchingNextPage) {
        void search.fetchNextPage()
      }
      setCursor(Math.min(active + 1, Math.max(hits.length - 1, 0)))
    } else if (event.key === "ArrowUp") {
      event.preventDefault()
      setCursor(Math.max(active - 1, 0))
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
          placeholder={placeholder}
          aria-label="Search history"
          aria-controls={listId}
          aria-describedby={hintId}
          aria-activedescendant={selected === undefined ? undefined : `${listId}-${selected.id}`}
          enterKeyHint="search"
          onChange={(event) => edit(event.target.value)}
          onKeyDown={onKeyDown}
        />
        <DialogClose asChild>
          <Button type="button" variant="ghost" size="icon" aria-label="Close search">
            <X aria-hidden />
          </Button>
        </DialogClose>
      </header>
      <div className="search-scope" data-busy={busy ? "" : undefined}>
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
          {tabs.map((tab) => {
            const Icon = { hash: Hash, search: Search, globe: Globe, at: AtSign }[tab.icon]
            return (
              <ToggleGroupItem key={tab.place} value={tab.place} className="search-place" onClick={resumeTyping}>
                <Icon aria-hidden />
                <span className="truncate">{tab.label}</span>
                {tab.count > 0 && <span className="search-count">{tab.count}</span>}
              </ToggleGroupItem>
            )
          })}
        </ToggleGroup>
        <p id={hintId} className="search-switch" aria-live="polite">
          <span className="sr-only">Searching {where === "here" ? here : where === "everywhere" ? "everywhere" : "your mentions"}. </span>
          {fine && (
            <>
              <Kbd>Tab</Kbd> <span aria-hidden>switches</span>
              <span className="sr-only">Tab switches where to search.</span>
            </>
          )}
        </p>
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
              <Button type="button" variant="outline" disabled={stale} onClick={() => {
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
                      aria-disabled={stale}
                      data-index={index}
                      className="hit"
                      onPointerMove={stale ? undefined : () => setCursor(index)}
                      onClick={stale ? undefined : () => pick(hit)}
                    >
                      <p className="hit-meta">
                        <span className="hit-nick" style={{ "--hue": nickHue(hit.nick) } as CSSProperties}>
                          {hit.nick}
                        </span>
                        {showPlace && <span className="hit-place">{names.get(hit.buffer) ?? "another channel"}</span>}
                        <time dateTime={new Date(hit.ts).toISOString()}>{clockTime(hit.ts)}</time>
                      </p>
                      <p className="hit-text">{highlight(hit.text, terms, words).map((segment, part) => (segment.hit ? <mark key={part}>{segment.text}</mark> : segment.text))}</p>
                    </div>
                  ))}
                </div>
              ))}
            </div>
            {body.button !== null && (
              <Button type="button" variant="ghost" className="more" disabled={stale || search.isFetchingNextPage} onClick={() => void search.fetchNextPage()}>
                {body.button}
              </Button>
            )}
          </>
        )}
      </div>
      {fine && (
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
