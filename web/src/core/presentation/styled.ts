import { noNicks, type NickFinder } from "@/core/roster"
import type { Message, Span } from "@/protocol"

export type Look = Omit<Span, "text">

export type Piece = {
  readonly text: string
  readonly look: Look | null
  readonly link: number
  readonly nick: { readonly name: string; readonly self: boolean } | null
}

export type Shown = {
  readonly pieces: readonly Piece[]
  readonly links: readonly string[]
}

const quoteMark = /^>[ \t]+(?=\S)/

export function quoteCut(text: string): number {
  return quoteMark.exec(text)?.[0].length ?? 0
}

const linkStart = /(?<=^|\s)https?:\/\//gi
const trailing = /[.,;:!?)\]}'"]+$/

type Range = { readonly from: number; readonly to: number }

function linksIn(text: string): Array<Range & { readonly href: string }> {
  const found: Array<Range & { readonly href: string }> = []
  for (const match of text.matchAll(linkStart)) {
    const from = match.index
    const end = text.slice(from).search(/\s/)
    const token = end < 0 ? text.slice(from) : text.slice(from, from + end)
    const href = token.slice(0, token.length - (trailing.exec(token)?.[0].length ?? 0))
    if (URL.canParse(href)) {
      found.push({ from, to: from + href.length, href })
    }
  }
  return found
}

export function messageBody(message: Message, showReply: boolean, nicks: NickFinder) {
  const said = shownOf(message, showReply)
  const cut = quoteCut(said)
  return { quote: cut > 0, ...shownText(message.text, message.style, said.slice(cut), nicks) }
}

function coloured(look: Look | null): boolean {
  return look !== null && (look.fg !== undefined || look.bg !== undefined || look.reverse === true)
}

function looksPlain(look: Look): boolean {
  return look.fg === undefined && look.bg === undefined && look.bold !== true && look.italic !== true && look.underline !== true && look.strike !== true && look.mono !== true && look.reverse !== true
}

function looksIn(full: string, style: readonly Span[], from: number): Array<Range & { readonly look: Look }> {
  if (style.map((span) => span.text).join("") !== full) {
    return []
  }
  const ranges: Array<Range & { readonly look: Look }> = []
  let at = -from
  for (const { text, ...look } of style) {
    if (!looksPlain(look)) {
      const display = look.reverse === true ? { ...look, fg: look.bg, bg: look.fg } : look
      ranges.push({ from: at, to: at + text.length, look: display })
    }
    at += text.length
  }
  return ranges
}

function boundary(range: Range | undefined, start: number) {
  if (!range) return Infinity
  return range.from > start ? range.from : range.to
}

export function shownText(full: string, style: readonly Span[] | undefined, shown: string = full, nicks: NickFinder = noNicks): Shown {
  const links = linksIn(shown)
  const looks = style && full.endsWith(shown) ? looksIn(full, style, full.length - shown.length) : []
  const hits = nicks(shown)
  let link = 0
  const names = links.length === 0 ? hits : hits.filter((name) => {
    while ((links[link]?.to ?? Infinity) <= name.from) link++
    return (links[link]?.from ?? Infinity) >= name.to
  })
  const pieces: Piece[] = []
  link = 0
  let span = 0
  let nick = 0
  let start = 0
  while (start < shown.length) {
    while ((looks[span]?.to ?? Infinity) <= start) span++
    while ((names[nick]?.to ?? Infinity) <= start) nick++
    while ((links[link]?.to ?? Infinity) <= start) link++
    const styleRange = looks[span]
    const name = names[nick]
    const url = links[link]
    const end = Math.min(shown.length, boundary(styleRange, start), boundary(name, start), boundary(url, start))
    const look = styleRange && styleRange.from <= start ? styleRange.look : null
    pieces.push({
      text: shown.slice(start, end), look,
      link: url && url.from <= start ? link : -1,
      nick: name && name.from <= start && !coloured(look) ? { name: name.nick, self: name.self } : null,
    })
    start = end
  }
  return { pieces, links: links.map((link) => link.href) }
}

export function shownOf(message: Message, showReply: boolean): string {
  return (showReply ? message.reply?.body : undefined) ?? message.text
}
