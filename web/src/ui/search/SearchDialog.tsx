import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query"
import { AtSign, Globe, Hash, Search, X } from "lucide-react"
import { useEffect, useId, useRef, useState, type CSSProperties, type KeyboardEvent } from "react"

import type { Buffer, BufferId, Message, MessageId, SearchQuery } from "@/protocol"

import { clockTime, dayLabel, nickHue, noAutofill, Panel, placeName, stored, useDebounced, useLookups, useMediaQuery, useSessionState } from "../kit"
import { Button, DialogClose, Kbd, ToggleGroup, ToggleGroupItem } from "../primitives"
import { highlight } from "./highlight"

export type SearchScope = "here" | "everywhere" | "mentions"

export type SearchRequest = { readonly text: string; readonly scope?: SearchScope }

type Props = {
  readonly request: SearchRequest | null
  readonly scope: Buffer | null
  readonly onClose: () => void
  readonly onJump: (buffer: BufferId, message: MessageId) => void
}

const typingPauseMs = 90

const lastPlace = stored<"here" | "everywhere">("snug.search.place", (value) => (value === "here" ? "here" : "everywhere"), "everywhere")

const tips: ReadonlyArray<{ example: string; meaning: string }> = [
  { example: "from:zeph", meaning: "what one nick said" },
  { example: "in:#help", meaning: "one channel" },
  { example: '"whole words"', meaning: "only those words, in that order" },
  { example: "-word", meaning: "leave out a word" },
  { example: "has:link", meaning: "lines with a link" },
  { example: "after:7d", meaning: "the last 7 days, or a date" },
]

export function SearchDialog({ request, scope, onClose, onJump }: Props) {
  return (
    <Panel open={request !== null} onClose={onClose} name="search" title="Search history" className="sm:h-[min(42rem,calc(100dvh-2*var(--panel-gap)))]">
      {request !== null && <SearchBody request={request} scope={scope} onJump={onJump} />}
    </Panel>
  )
}

function filters(query: SearchQuery): string[] {
  return [
    ...query.from.map((nick) => `from ${nick}`),
    ...query.in.map((name) => `in ${name}`),
    ...query.excluded.map((term) => `without "${term}"`),
    ...(query.hasLink ? ["with a link"] : []),
    ...(query.mentions ? ["mentions you"] : []),
    ...(query.after === undefined ? [] : [`after ${new Date(query.after).toLocaleDateString()}`]),
    ...(query.before === undefined ? [] : [`before ${new Date(query.before).toLocaleDateString()}`]),
  ]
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
  const waiting = useSessionState((state) => state.buffers.reduce((total, entry) => total + (entry.muted ? 0 : entry.mentions), 0))
  const fine = useMediaQuery("(hover: hover) and (pointer: fine)")
  const places: readonly SearchScope[] = scope === null ? ["everywhere", "mentions"] : ["here", "everywhere", "mentions"]
  const [where, setWhere] = useState<SearchScope>(() => {
    const wanted = request.scope ?? lastPlace.read()
    return places.includes(wanted) ? wanted : "everywhere"
  })
  const [text, setText] = useState(request.text)
  const [cursor, setCursor] = useState(0)
  const [now] = useState(() => Date.now())
  const listId = useId()
  const hintId = useId()
  const results = useRef<HTMLDivElement>(null)
  const settled = useDebounced(text.trim(), typingPauseMs)
  const asked = where === "mentions" ? `is:mention ${settled}`.trim() : settled
  const inside = where === "here" && scope !== null ? scope.id : null
  const here = scope === null ? "" : placeName(scope, networks)

  const search = useInfiniteQuery({
    queryKey: ["search", asked, inside],
    queryFn: ({ pageParam, signal }) => lookups.search(asked, inside, pageParam, signal),
    initialPageParam: null as MessageId | null,
    getNextPageParam: (last) => last.next ?? null,
    enabled: asked !== "",
    placeholderData: keepPreviousData,
    staleTime: 5_000,
    retry: false,
  })

  const pages = asked === "" ? [] : (search.data?.pages ?? [])
  const hits = pages.flatMap((page) => page.hits)
  const first = pages[0]
  const terms = first?.query.terms ?? []
  const words = first?.query.words ?? []
  const chips = first === undefined ? [] : filters(first.query).filter((chip) => where !== "mentions" || chip !== "mentions you")
  const names = new Map(buffers.map((buffer) => [buffer.id, placeName(buffer, networks)]))
  const active = Math.min(cursor, Math.max(hits.length - 1, 0))
  const busy = asked !== "" && (search.isFetching || text.trim() !== settled)
  const selected = hits[active]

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
    if (event.key === "Tab") {
      event.preventDefault()
      event.stopPropagation()
      const step = event.shiftKey ? -1 : 1
      choose(places[(places.indexOf(where) + step + places.length) % places.length] ?? "everywhere")
    } else if (event.key === "ArrowDown") {
      event.preventDefault()
      if (active >= hits.length - 1 && search.hasNextPage && !search.isFetchingNextPage) {
        void search.fetchNextPage()
      }
      setCursor(Math.min(active + 1, Math.max(hits.length - 1, 0)))
    } else if (event.key === "ArrowUp") {
      event.preventDefault()
      setCursor(Math.max(active - 1, 0))
    } else if (event.key === "Enter" && selected !== undefined) {
      event.preventDefault()
      pick(selected)
    }
  }

  const placeholder = where === "mentions" ? "Search the lines that mention you" : where === "here" ? `Search ${here}` : "Search every channel and chat"

  return (
    <>
      <header className="sheet-head search-head">
        <Search size={18} aria-hidden />
        <input
          {...noAutofill}
          type="text"
          role="searchbox"
          className="search-input"
          value={text}
          placeholder={placeholder}
          aria-label="Search history"
          aria-controls={listId}
          aria-describedby={hintId}
          aria-activedescendant={selected === undefined ? undefined : `${listId}-${selected.id}`}
          enterKeyHint="search"
          onChange={(event) => {
            setText(event.target.value)
            setCursor(0)
          }}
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
          aria-label="Where to search"
          value={where}
          onValueChange={(next) => {
            if (places.includes(next as SearchScope)) {
              choose(next as SearchScope)
            }
          }}
        >
          {scope !== null && (
            <ToggleGroupItem value="here" className="search-place">
              {scope.kind === "channel" ? <Hash aria-hidden /> : <Search aria-hidden />}
              <span className="truncate">{scope.kind === "channel" ? here.replace(/^#/, "") : here}</span>
            </ToggleGroupItem>
          )}
          <ToggleGroupItem value="everywhere" className="search-place">
            <Globe aria-hidden />
            Everywhere
          </ToggleGroupItem>
          <ToggleGroupItem value="mentions" className="search-place">
            <AtSign aria-hidden />
            Mentions
            {waiting > 0 && <span className="search-count">{waiting}</span>}
          </ToggleGroupItem>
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
        {asked === "" ? (
          <div className="search-tips">
            <p>{where === "here" ? `Words or parts of words in ${here}, newest first.` : "Words or parts of words, newest first, from every channel and chat."}</p>
            <div className="search-filters">
              {tips.map((tip) => (
                <button key={tip.example} type="button" className="search-filter" onClick={() => setText(`${text}${text === "" || text.endsWith(" ") ? "" : " "}${tip.example} `)}>
                  <code>{tip.example}</code>
                  <span>{tip.meaning}</span>
                </button>
              ))}
            </div>
          </div>
        ) : search.isError ? (
          <div className="search-message" role="alert">
            <p>The search did not finish.</p>
            <Button type="button" variant="outline" onClick={() => void search.refetch()}>
              Search again
            </Button>
          </div>
        ) : first === undefined ? (
          <p className="search-message">Searching</p>
        ) : first.empty ? (
          <p className="search-message">Add a word to look for, or a filter such as from:nick.</p>
        ) : hits.length === 0 ? (
          <div className="search-message">
            {where === "mentions" ? <p>{settled === "" ? "No one has mentioned you yet." : "No mention of you has those words."}</p> : <p>Nothing matches{where === "here" ? ` in ${here}` : ""}.</p>}
            {where === "here" && (
              <Button type="button" variant="outline" onClick={() => choose("everywhere")}>
                Search everywhere
                {fine && <Kbd>Tab</Kbd>}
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
                      aria-selected={index === active}
                      data-index={index}
                      className="hit"
                      onPointerMove={() => setCursor(index)}
                      onClick={() => pick(hit)}
                    >
                      <p className="hit-meta">
                        <span className="hit-nick" style={{ "--hue": nickHue(hit.nick) } as CSSProperties}>
                          {hit.nick}
                        </span>
                        {where !== "here" && <span className="hit-place">{names.get(hit.buffer) ?? "another channel"}</span>}
                        <time dateTime={new Date(hit.ts).toISOString()}>{clockTime(hit.ts)}</time>
                      </p>
                      <p className="hit-text">{highlight(hit.text, terms, words).map((segment, part) => (segment.hit ? <mark key={part}>{segment.text}</mark> : segment.text))}</p>
                    </div>
                  ))}
                </div>
              ))}
            </div>
            {search.hasNextPage && (
              <Button type="button" variant="ghost" className="more" disabled={search.isFetchingNextPage} onClick={() => void search.fetchNextPage()}>
                {search.isFetchingNextPage ? "Loading older results" : "Show older results"}
              </Button>
            )}
          </>
        )}
      </div>
      {fine && (
        <p className="search-keys">
          <Kbd>↑</Kbd>
          <Kbd>↓</Kbd>
          <span>move</span>
          <Kbd>Enter</Kbd>
          <span>open</span>
          <Kbd>Tab</Kbd>
          <span>where</span>
          <Kbd>Esc</Kbd>
          <span>close</span>
        </p>
      )}
    </>
  )
}
