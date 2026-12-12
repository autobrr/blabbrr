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

function looksIn(full: string, style: readonly Span[] | undefined, from: number): Array<Range & { readonly look: Look }> {
  if (style === undefined || style.map((span) => span.text).join("") !== full) {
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

export function shownText(full: string, style: readonly Span[] | undefined, shown: string = full, nicks: NickFinder = noNicks): Shown {
  const from = full.endsWith(shown) ? full.length - shown.length : 0
  const links = linksIn(shown)
  const looks = looksIn(full, full.endsWith(shown) ? style : undefined, from)
  const names = nicks(shown).filter((name) => !links.some((link) => name.from < link.to && link.from < name.to))
  const cuts = new Set([0, shown.length])
  for (const range of [...links, ...looks, ...names]) {
    cuts.add(Math.min(Math.max(range.from, 0), shown.length))
    cuts.add(Math.min(Math.max(range.to, 0), shown.length))
  }
  const sorted = [...cuts].sort((a, b) => a - b)
  const pieces: Piece[] = []
  for (let index = 1; index < sorted.length; index++) {
    const start = sorted[index - 1] ?? 0
    const end = sorted[index] ?? 0
    const inside = (range: Range) => range.from <= start && start < range.to
    const look = looks.find(inside)?.look ?? null
    const name = names.find(inside)
    pieces.push({ text: shown.slice(start, end), look, link: links.findIndex(inside), nick: name === undefined || coloured(look) ? null : { name: name.nick, self: name.self } })
  }
  return { pieces, links: links.map((link) => link.href) }
}

export function shownOf(message: Message, showReply: boolean): string {
  return (showReply ? message.reply?.body : undefined) ?? message.text
}
