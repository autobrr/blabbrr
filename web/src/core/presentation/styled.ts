import { noNicks, type NickFinder } from "@/core/roster"
import type { BufferId, Message, Span } from "@/protocol"

export type Look = Omit<Span, "text">

export type Piece = {
  readonly text: string
  readonly look: Look | null
  readonly link: number
  readonly nick: { readonly name: string; readonly self: boolean } | null
}

type TextLink = string | { readonly buffer: BufferId; readonly channel: string }

export type Shown = {
  readonly pieces: readonly Piece[]
  readonly links: readonly TextLink[]
}

const quoteMark = /^>[ \t]+(?=\S)/

export function quoteCut(text: string): number {
  return quoteMark.exec(text)?.[0].length ?? 0
}

const linkToken = /(?<![\p{L}\p{N}])https?:\/\/[^\s<>"]*|(?<=^|[\s([{"'“‘<,])#[^\s,:<>\p{Cc}]+/giu
const sentenceEnd = /[\p{Sentence_Terminal}\p{Pe}\p{Pf}.,;'"…、，؛،；：]/u
const urlEnd = new RegExp(sentenceEnd.source + "|:", "u")
const pairs: Readonly<Record<string, string>> = { "(": ")", "[": "]", "{": "}" }

function trimmed(token: string, start: number, ends = sentenceEnd): string {
  const closers: string[] = []
  let end = start
  let offset = start
  for (const char of token.slice(start)) {
    offset += char.length
    const close = pairs[char]
    if (close) closers.push(close)
    if (char === closers.at(-1)) closers.pop()
    else if (ends.test(char)) continue
    end = offset
  }
  return token.slice(0, end)
}

type Range = { readonly from: number; readonly to: number }

function linksIn(text: string, buffer?: BufferId) {
  if (!text.includes("://") && (buffer === undefined || !text.includes("#"))) return []
  const found: Array<Range & { readonly target: TextLink }> = []
  linkToken.lastIndex = 0
  for (let match = linkToken.exec(text); match !== null; match = linkToken.exec(text)) {
    const from = match.index
    if (match[0].startsWith("#")) {
      if (buffer === undefined) continue
      const channel = trimmed(match[0], 1)
      if (channel.length > 1) found.push({ from, to: from + channel.length, target: { buffer, channel } })
    } else {
      const url = trimmed(match[0], match[0].indexOf("//") + 2, urlEnd)
      if (URL.canParse(url)) found.push({ from, to: from + url.length, target: url })
    }
  }
  return found
}

const maxPreviews = 5

function previewLinks(links: Shown["links"]) {
  const urls: string[] = []
  for (const link of links) {
    if (typeof link !== "string" || urls.includes(link)) continue
    urls.push(link)
    if (urls.length === maxPreviews) break
  }
  return urls
}

export function messageBody(message: Message, showReply: boolean, nicks: NickFinder) {
  const said = shownOf(message, showReply)
  const cut = quoteCut(said)
  const body = shownText(message.text, message.style, said.slice(cut), nicks, message.buffer)
  const inlineAuthor = message.kind === "action" ? { name: message.nick, self: message.self } : undefined
  return { quote: cut > 0, inlineAuthor, ...body, previews: previewLinks(body.links) }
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

export function shownText(full: string, style: readonly Span[] | undefined, shown: string = full, nicks: NickFinder = noNicks, buffer?: BufferId): Shown {
  const links = linksIn(shown, buffer)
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
    const target = links[link]
    const end = Math.min(shown.length, boundary(styleRange, start), boundary(name, start), boundary(target, start))
    const look = styleRange && styleRange.from <= start ? styleRange.look : null
    pieces.push({
      text: shown.slice(start, end), look,
      link: target && target.from <= start ? link : -1,
      nick: name && name.from <= start && !coloured(look) ? { name: name.nick, self: name.self } : null,
    })
    start = end
  }
  return { pieces, links: links.map((link) => link.target) }
}

export function shownOf(message: Message, showReply: boolean): string {
  return (showReply ? message.reply?.body : undefined) ?? message.text
}
