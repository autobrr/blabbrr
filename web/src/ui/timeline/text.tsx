import { useEffect, useRef, type CSSProperties, type ReactNode } from "react"

import type { NickFinder } from "@/core/roster"
import type { BufferId, Span } from "@/protocol"

import { nickHue, useSession } from "../kit"
import { shownText, type Look, type Piece, type Shown } from "@/core/presentation"

function channel(hex: string, at: number): number {
  const value = parseInt(hex.slice(at, at + 2), 16) / 255
  return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
}

export function inkOn(background: string): string {
  const luminance = 0.2126 * channel(background, 1) + 0.7152 * channel(background, 3) + 0.0722 * channel(background, 5)
  return luminance > 0.179 ? "#000000" : "#ffffff"
}

function flag(on: boolean | undefined): "" | undefined {
  return on === true ? "" : undefined
}

function named(piece: Piece, key: number): ReactNode {
  if (piece.nick === null) {
    return piece.text
  }
  return (
    <span key={key} className="nick-ref" data-self={flag(piece.nick.self)} style={{ "--hue": nickHue(piece.nick.name) } as CSSProperties}>
      {piece.text}
    </span>
  )
}

function styledPiece(piece: Piece, key: number, look: Look): ReactNode {
  const { fg, bg } = look
  const colours = { "--irc-fg": fg, "--irc-bg": bg, "--irc-on": bg === undefined ? undefined : inkOn(bg) } as CSSProperties
  return (
    <span
      key={key}
      className="irc"
      style={colours}
      data-fg={fg === undefined ? undefined : ""}
      data-bg={bg === undefined ? undefined : ""}
      data-bold={flag(look.bold)}
      data-italic={flag(look.italic)}
      data-underline={flag(look.underline)}
      data-strike={flag(look.strike)}
      data-mono={flag(look.mono)}
      data-reverse={flag(look.reverse)}
    >
      {named(piece, key)}
    </span>
  )
}

function pieceOf(piece: Piece, key: number): ReactNode {
  return piece.look === null ? named(piece, key) : styledPiece(piece, key, piece.look)
}

export function messageText(full: string, style: readonly Span[] | undefined, shown: string = full, nicks?: NickFinder): ReactNode[] {
  return messagePieces(shownText(full, style, shown, nicks))
}

function ChannelLink({ buffer, name, children }: { buffer: BufferId; name: string; children: ReactNode }) {
  const session = useSession()
  const pending = useRef<number | undefined>(undefined)
  const cancel = () => window.clearTimeout(pending.current)
  useEffect(() => cancel, [buffer, name, session])
  return (
    <a
      className="channel-ref"
      role="link"
      tabIndex={0}
      onPointerDown={cancel}
      onClick={(event) => {
        const selecting = () => window.getSelection()?.isCollapsed === false
        if (event.detail > 1 || selecting()) return
        if (event.detail === 0 || ("pointerType" in event.nativeEvent && event.nativeEvent.pointerType === "touch")) {
          session.followChannel(buffer, name)
          return
        }
        pending.current = window.setTimeout(() => {
          if (!selecting()) session.followChannel(buffer, name)
        }, 400)
      }}
      onKeyDown={(event) => {
        if (event.key !== "Enter") return
        event.preventDefault()
        cancel()
        if (!event.repeat) session.followChannel(buffer, name)
      }}
    >
      {children}
    </a>
  )
}

export function messagePieces({ pieces, links }: Shown): ReactNode[] {
  const out: ReactNode[] = []
  let index = 0
  while (index < pieces.length) {
    const first = pieces[index]
    if (first === undefined) {
      break
    }
    if (first.link < 0) {
      out.push(pieceOf(first, index))
      index++
      continue
    }
    const start = index
    const inside: ReactNode[] = []
    for (let piece = pieces[index]; piece !== undefined && piece.link === first.link; piece = pieces[++index]) {
      inside.push(pieceOf(piece, index))
    }
    const target = links[first.link]
    const key = `link-${start}`
    out.push(typeof target === "object"
      ? <ChannelLink key={key} buffer={target.buffer} name={target.channel}>{inside}</ChannelLink>
      : <a key={key} href={target} target="_blank" rel="noreferrer noopener">{inside}</a>)
  }
  return out
}

export function RichText({ text, style }: { readonly text: string; readonly style?: readonly Span[] }): ReactNode {
  return messageText(text, style)
}
