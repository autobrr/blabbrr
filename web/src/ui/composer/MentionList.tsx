import { useEffect, useRef, type CSSProperties } from "react"

import { mentionNote, type MentionPanel } from "@/core/presentation"

import { nickHue } from "../kit"
import { useEmojiTap } from "./useEmojiTap"

type Props = {
  readonly id: string
  readonly mentions: MentionPanel
  readonly active: number
  readonly onPick: (nick: string, base?: string) => void
  readonly onPoint: (index: number) => void
}

export function MentionList({ id, mentions, active, onPick, onPoint }: Props) {
  const tap = useEmojiTap()
  const emojiList = mentions.key.startsWith("emoji:")
  const note = mentionNote(mentions, active)
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    list.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" })
  }, [active])
  return (
    <div className="mentions" onPointerDown={(event) => event.preventDefault()}>
      {mentions.options.length > 0 && (
        <div ref={list} id={id} role="listbox" aria-label={mentions.label} className="mentions-list" data-emoji={emojiList || undefined} {...(emojiList && tap)}>
          {mentions.options.map((hit, index) => {
            const { mark, highlight } = hit
            const emoji = "glyph" in hit ? hit : null
            return (
              <div
                key={hit.nick}
                id={`${id}-${index}`}
                role="option"
                aria-selected={index === active}
                data-index={index}
                className="mention"
                onClick={() => onPick(hit.nick, emoji?.base)}
                onPointerMove={() => index !== active && onPoint(index)}
              >
                {emoji ? <span className="text-xl">{emoji.glyph}</span> : !mentions.command && <span className="mention-role" title={mark?.title}>{mark?.symbol}</span>}
                <span
                  className={mentions.command || emoji ? "mention-nick" : "mention-nick nick-ref"}
                  style={mentions.command || emoji ? undefined : { "--hue": nickHue(hit.nick) } as CSSProperties}
                >
                  {highlight ? <>{highlight.before}<mark>{highlight.text}</mark>{highlight.after}</> : hit.nick}
                </span>
                {hit.activity && <span className={emoji ? "mention-active truncate max-w-1/2" : "mention-active"}>{hit.activity}</span>}
              </div>
            )
          })}
        </div>
      )}
      {note && <p className="mentions-note" role="status">{note}</p>}
    </div>
  )
}
