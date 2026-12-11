import { AtSign, X } from "lucide-react"
import { useId, useMemo, useRef, useState, type ClipboardEvent, type CSSProperties } from "react"

import type { BufferId, MentionHit, MessageId } from "@/protocol"

import { nickHue, placeName, TextInput, useDebounced, useSessionState } from "../kit"
import { Button } from "../primitives"
import { usePingWords, usePreview } from "./pings"
import { addTyped, cleaned, minLength, runes, sameWord } from "./words"

type Props = { readonly onJump: (buffer: BufferId, message: MessageId) => void }

const separator = /[,;\n]/

export function PingWords({ onJump }: Props) {
  const pings = usePingWords()
  const nickList = useSessionState((state) => [...new Set(state.networks.map((network) => network.nick).filter((nick) => nick !== ""))].join("\n"))
  const nicks = useMemo(() => (nickList === "" ? [] : nickList.split("\n")), [nickList])
  const [draft, setDraft] = useState("")
  const [removed, setRemoved] = useState<{ readonly word: string; readonly at: number } | null>(null)
  const field = useRef<HTMLInputElement>(null)
  const hintId = useId()
  const words = pings.words ?? []

  const add = (text: string): boolean => {
    setRemoved(null)
    const result = addTyped(pings.current(), text)
    if (result.problem !== null) {
      pings.explain(result.problem)
      return false
    }
    if (result.added.length > 0) {
      pings.change(result.words)
    }
    const repeated = result.already[0]
    pings.explain(result.added.length === 0 && repeated !== undefined ? `“${repeated}” already pings you.` : null)
    return true
  }

  const type = (value: string) => {
    if (!separator.test(value)) {
      setDraft(value)
      return
    }
    const parts = value.split(separator)
    const rest = parts.pop() ?? ""
    setDraft(add(parts.join(",")) ? rest.trimStart() : value)
  }

  const paste = (event: ClipboardEvent<HTMLInputElement>) => {
    const text = event.clipboardData.getData("text")
    if (separator.test(text)) {
      event.preventDefault()
      if (add(`${draft},${text}`)) {
        setDraft("")
      }
    }
  }

  const remove = (word: string) => {
    const before = pings.current()
    pings.change(before.filter((kept) => kept !== word))
    setRemoved({ word, at: before.indexOf(word) })
    field.current?.focus({ preventScroll: true })
  }

  const undo = () => {
    if (removed === null) {
      return
    }
    const now = pings.current()
    if (!now.some((kept) => sameWord(kept, removed.word))) {
      pings.change([...now.slice(0, removed.at), removed.word, ...now.slice(removed.at)])
    }
    setRemoved(null)
    field.current?.focus({ preventScroll: true })
  }

  const typed = cleaned(draft)
  const settled = useDebounced(typed, 300)
  const trying = runes(settled) >= minLength && !words.some((word) => sameWord(word, settled))

  return (
    <div className="pings">
      <p id={hintId} className="pings-hint">
        A message mentions you when it has your nick or one of these words or phrases on its own, in any case. New words count from now on.
      </p>
      <ul className="word-chips" aria-label="Words that ping you">
        {nicks.map((nick) => (
          <li key={`nick-${nick}`} className="word-chip" data-nick="" title="Your nick always pings you">
            <AtSign size={13} aria-hidden />
            <span>{nick}</span>
            <span className="sr-only">, your nick, always on</span>
          </li>
        ))}
        {words.map((word) => (
          <li key={word} className="word-chip">
            <span>{word}</span>
            <button type="button" aria-label={`Stop pinging on “${word}”`} title="Remove" onClick={() => remove(word)}>
              <X size={14} aria-hidden />
            </button>
          </li>
        ))}
      </ul>
      <form
        className="pings-add"
        onSubmit={(event) => {
          event.preventDefault()
          if (add(draft)) {
            setDraft("")
          }
        }}
      >
        <TextInput
          ref={field}
          value={draft}
          placeholder="Add a word or phrase"
          aria-label="Add a word or phrase that pings you"
          aria-describedby={hintId}
          enterKeyHint="done"
          onChange={(event) => type(event.target.value)}
          onPaste={paste}
        />
        <Button type="submit" variant="outline" disabled={typed === ""}>
          Add
        </Button>
      </form>
      <p className="pings-undo" role="status">
        {removed !== null && (
          <>
            “{removed.word}” no longer pings you.
            <Button type="button" variant="link" size="sm" onClick={undo}>
              Undo
            </Button>
          </>
        )}
      </p>
      <p className="form-error" role="alert" data-shown={pings.problem === null ? undefined : ""}>
        {pings.problem ?? (pings.failed ? "Your words did not load. Close Settings and open it again." : null)}
      </p>
      <Preview words={trying ? [settled] : words} trying={trying ? settled : null} onJump={onJump} />
    </div>
  )
}

function Preview({ words, trying, onJump }: { readonly words: readonly string[]; readonly trying: string | null; readonly onJump: Props["onJump"] }) {
  const { preview, loading } = usePreview(words)
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  if (words.length === 0) {
    return null
  }
  const subject = trying === null ? "your words" : `“${trying}”`
  const recent = preview === undefined ? "" : preview.scanned === 1 ? "In the last message" : `In the last ${preview.scanned.toLocaleString()} messages`
  const summary =
    preview === undefined
      ? "Looking through recent messages"
      : preview.count === 0
        ? `${recent}, ${subject} would not have pinged you.`
        : `${recent}, ${subject} would have pinged you ${preview.count === 1 ? "once" : `${preview.count.toLocaleString()} times`}.`
  return (
    <div className="ping-preview" aria-busy={loading}>
      <p aria-live="polite">{summary}</p>
      {preview !== undefined && preview.hits.length > 0 && (
        <ul>
          {preview.hits.map((hit) => (
            <li key={hit.message.id}>
              <Hit hit={hit} where={whereOf(hit, buffers, networks)} onJump={onJump} />
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

type Places = Parameters<typeof placeName>
type Buffers = ReadonlyArray<Places[0] & { readonly id: BufferId }>

function whereOf(hit: MentionHit, buffers: Buffers, networks: Places[1]): string {
  const buffer = buffers.find((entry) => entry.id === hit.message.buffer)
  return buffer === undefined ? "" : placeName(buffer, networks)
}

function Hit({ hit, where, onJump }: { readonly hit: MentionHit; readonly where: string; readonly onJump: Props["onJump"] }) {
  return (
    <button type="button" className="ping-hit" title="Jump to this message" onClick={() => onJump(hit.message.buffer, hit.message.id)}>
      <span className="ping-where">
        <span>{where}</span>
        <span className="ping-nick" style={{ "--hue": nickHue(hit.message.nick) } as CSSProperties}>
          {hit.message.nick}
        </span>
      </span>
      <span className="hit-text">
        {hit.before}
        <mark>{hit.match}</mark>
        {hit.after}
      </span>
    </button>
  )
}
