import { useEffect, useRef, type CSSProperties, type ReactNode } from "react"

import { roleMark } from "@/core/roster"

import { nickHue, plural } from "../kit"
import type { MentionHit, Mentions } from "@/core/presentation"

type Props = {
  readonly id: string
  readonly mentions: Mentions
  readonly active: number
  readonly stem: string
  readonly loading: boolean
  readonly onPick: (nick: string) => void
  readonly onPoint: (index: number) => void
}

function marked(hit: MentionHit): ReactNode {
  if (hit.match === null) {
    return hit.nick
  }
  const { start, end } = hit.match
  return (
    <>
      {hit.nick.slice(0, start)}
      <mark>{hit.nick.slice(start, end)}</mark>
      {hit.nick.slice(end)}
    </>
  )
}

export function MentionList({ id, mentions, active, stem, loading, onPick, onPoint }: Props) {
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    list.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" })
  }, [active])
  const rest = mentions.total - mentions.hits.length
  return (
    <div className="mentions" onPointerDown={(event) => event.preventDefault()}>
      {mentions.hits.length > 0 ? (
        <div ref={list} id={id} role="listbox" aria-label="People to mention" className="mentions-list">
          {mentions.hits.map((hit, index) => {
            const mark = roleMark(hit.role)
            return (
              <div
                key={hit.nick}
                id={`${id}-${index}`}
                role="option"
                aria-selected={index === active}
                data-index={index}
                className="mention"
                onClick={() => onPick(hit.nick)}
                onPointerMove={() => index !== active && onPoint(index)}
              >
                <span className="mention-role" title={mark?.title}>
                  {mark?.symbol}
                </span>
                <span className="mention-nick nick-ref" style={{ "--hue": nickHue(hit.nick) } as CSSProperties}>
                  {marked(hit)}
                </span>
                {hit.active && <span className="mention-active">talked lately</span>}
              </div>
            )
          })}
        </div>
      ) : (
        <p className="mentions-note" role="status">
          {loading ? "Finding the people here…" : stem === "" ? "No one else is here." : `No one here has “${stem}” in their nick.`}
        </p>
      )}
      {rest > 0 && <p className="mentions-note">{`${plural(rest, "more nick matches", "more nicks match")}. Type more letters to narrow it down.`}</p>}
    </div>
  )
}
