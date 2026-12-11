import type { Timeline } from "@/core/timeline"
import type { ChannelSettings, ListEntry, ListName, Message, MessageId, Moderation, ModerationKind } from "@/protocol"

import { credit } from "../topic"

export type Settings = ChannelSettings["settings"]

export type Switch = "inviteOnly" | "moderated" | "topicLock"

export type Slot = Switch | "topic" | "key" | "limit" | `${ListName} ${string}`

export type Change = { readonly state: "sending"; readonly action: Moderation } | { readonly state: "landed"; readonly action: Moderation } | { readonly state: "failed"; readonly reason: string }

export type Changes = ReadonlyMap<Slot, Change>

export const switches: ReadonlyArray<{ readonly kind: Switch; readonly label: string; readonly hint: string }> = [
  { kind: "inviteOnly", label: "Invite only", hint: "People need an invite to join." },
  { kind: "moderated", label: "Moderated", hint: "Only voiced people and operators can talk." },
  { kind: "topicLock", label: "Lock the topic", hint: "Only operators can change the topic." },
]

type ListWords = { readonly title: string; readonly hint: string; readonly lift: Lift; readonly empty: string }

export const listWords: Readonly<Record<ListName, ListWords>> = {
  bans: { title: "Bans", hint: "They cannot join.", lift: "unban", empty: "No one is banned." },
  quiets: { title: "Quiets", hint: "They can stay, but cannot talk.", lift: "unquiet", empty: "No one is quieted." },
  exemptions: { title: "Exceptions", hint: "They can join even when a ban matches them.", lift: "unexempt", empty: "No exceptions." },
  invexes: { title: "Invite exceptions", hint: "They can join without an invite.", lift: "uninvex", empty: "No invite exceptions." },
}

type Lift = Extract<ModerationKind, "unban" | "unquiet" | "unexempt" | "uninvex">

const lifted: Readonly<Record<Lift, ListName>> = { unban: "bans", unquiet: "quiets", unexempt: "exemptions", uninvex: "invexes" }

export function applied(settings: Settings, action: Moderation): Settings {
  const on = action.on === true
  switch (action.kind) {
    case "inviteOnly":
    case "moderated":
    case "topicLock":
      return { ...settings, [action.kind]: on }
    case "key":
      return { ...settings, key: on ? action.text?.trim() : undefined }
    case "limit": {
      const limit = Number.parseInt(action.text ?? "", 10)
      return { ...settings, limit: on && limit > 0 ? limit : undefined }
    }
    case "unban":
    case "unquiet":
    case "unexempt":
    case "uninvex":
      return lift(settings, lifted[action.kind], action.mask)
    case "kick":
    case "ban":
    case "quiet":
    case "op":
    case "deop":
    case "voice":
    case "devoice":
    case "topic":
    case "invite":
      return settings
  }
}

function lift(settings: Settings, list: ListName, mask: string | undefined): Settings {
  if (mask === undefined) {
    return settings
  }
  return {
    ...settings,
    lists: settings.lists.map((each) => (each.name === list ? { ...each, entries: each.entries.filter((entry) => entry.mask !== mask) } : each)),
  }
}

export function entryCredit(entry: ListEntry, now: number): string {
  const at = entry.at === undefined ? undefined : Date.parse(entry.at)
  return credit("Set", { by: entry.by, at: at !== undefined && Number.isFinite(at) ? at : undefined }, now)
}

export function limitText(text: string): string | null {
  const trimmed = text.trim()
  return /^[1-9]\d{0,5}$/.test(trimmed) ? trimmed : null
}

export function entrySlot(list: ListName, mask: string): Slot {
  return `${list} ${mask}`
}

export function changed(changes: Changes, slot: Slot, change: Change | null): Changes {
  const next = new Map(changes)
  if (change === null) {
    next.delete(slot)
  } else {
    next.set(slot, change)
  }
  return next
}

const isSwitch = (slot: Slot): slot is Switch => switches.some((each) => each.kind === slot)

export function shown(settings: Settings, changes: Changes): Settings {
  let view = settings
  for (const [slot, change] of changes) {
    if (change.state === "landed" || (change.state === "sending" && isSwitch(slot))) {
      view = applied(view, change.action)
    }
  }
  return view
}

export function lastOutsideChange(timeline: Timeline | undefined): MessageId | null {
  if (timeline === undefined) {
    return null
  }
  const outside = (messages: readonly Message[]) => messages.findLast((message) => message.kind === "mode" && !message.self)?.id
  return (timeline.edge.kind === "detached" ? outside(timeline.edge.tail) : undefined) ?? outside(timeline.chunks.at(-1)?.messages ?? []) ?? null
}
