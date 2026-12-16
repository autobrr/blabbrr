import { useEffect, useRef, type CSSProperties } from "react"

import { mentionNote, type MentionPanel } from "@/core/presentation"

import { nickHue } from "../kit"

type Props = {
  readonly id: string
  readonly mentions: MentionPanel
  readonly active: number
  readonly onPick: (nick: string) => void
  readonly onPoint: (index: number) => void
}

export function MentionList({ id, mentions, active, onPick, onPoint }: Props) {
  const note = mentionNote(mentions, active)
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    list.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" })
  }, [active])
  return (
    <div className="mentions" onPointerDown={(event) => event.preventDefault()}>
      {mentions.options.length > 0 && (
        <div ref={list} id={id} role="listbox" aria-label={mentions.label} className="mentions-list">
          {mentions.options.map((hit, index) => {
            const { mark, highlight } = hit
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
                {!mentions.command && <span className="mention-role" title={mark?.title}>{mark?.symbol}</span>}
                <span
                  className={mentions.command ? "mention-nick" : "mention-nick nick-ref"}
                  style={mentions.command ? undefined : { "--hue": nickHue(hit.nick) } as CSSProperties}
                >
                  {highlight ? <>{highlight.before}<mark>{highlight.text}</mark>{highlight.after}</> : hit.nick}
                </span>
                {hit.activity && <span className="mention-active">{hit.activity}</span>}
              </div>
            )
          })}
        </div>
      )}
      {note && <p className="mentions-note" role="status">{note}</p>}
    </div>
  )
}
