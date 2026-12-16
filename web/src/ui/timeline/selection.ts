import type { ClipboardEvent } from "react"

import { copyTranscript, type TranscriptLine } from "@/core/presentation"

function field(parent: Element, row: Element): keyof TranscriptLine | undefined {
  if (parent.closest(".sr-only, .secrecy")) return
  if (parent.closest(".text, .row-event > .body, .row-event li")) return "body"
  if (parent.closest(".reply-nick")) return "replyNick"
  if (parent.closest(".reply-snippet")) return "replyText"
  if (!row.hasAttribute("data-lead")) return
  if (parent.closest("time")) return "time"
  if (row.getAttribute("data-kind") === "action") return
  if (parent.closest(".via")) return "via"
  if (parent.closest(".nick")) return "author"
}

export function copySelection(event: ClipboardEvent<HTMLElement>) {
  const selection = window.getSelection()
  if (event.defaultPrevented || !selection || selection.isCollapsed || selection.rangeCount !== 1) return
  const range = selection.getRangeAt(0)
  const root = range.commonAncestorContainer
  if (!(root instanceof Element) || !event.currentTarget.contains(root)) return
  if (root.closest(".text") && !root.querySelector(".sr-only, .secrecy")) return

  const lines: TranscriptLine[] = []
  let last: Element | null = null
  let line: TranscriptLine = {}
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (!range.intersectsNode(node) || !node.parentElement) continue
    const parent = node.parentElement
    const row = parent.closest(".row-event li, .row")
    if (!row || parent.closest("details:not([open]) ul")) continue
    const key = field(parent, row)
    if (!key) continue
    const start = node === range.startContainer ? range.startOffset : 0
    const end = node === range.endContainer ? range.endOffset : undefined
    const text = node.textContent?.slice(start, end)
    if (!text) continue
    if (row !== last) {
      line = {}
      lines.push(line)
      last = row
    }
    line[key] = (line[key] ?? "") + text
  }
  const text = copyTranscript(lines)
  if (text) {
    event.clipboardData.setData("text/plain", text)
    event.preventDefault()
  }
}
