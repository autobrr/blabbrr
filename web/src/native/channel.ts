import { channelSettings, channelTitle, topicEditor } from "@/core/presentation"
import type { Session } from "@/core/session"
import type { Api } from "@/core/transport"
import type { BufferId } from "@/protocol"

import { entryCredit } from "./topic"

type Input = { base: string; text: string }
export type ChannelDrafts = Partial<Record<"topic" | "key" | "limit", Input>>

export function openChannel(room: BufferId, session: Session, api: Api, notice: (message: string) => void) {
  const now = Date.now()
  const editor = channelSettings.editor(() => api.channelSettings(room), (action) => session.submitForm(session.moderate(room, action)), notice)
  editor.start(session.onResume)
  let seen: readonly string[] = []
  return {
    room, editor,
    panel(drafts: ChannelDrafts) {
      const channel = session.getState().buffers.find((entry) => entry.id === room && entry.kind === "channel" && !entry.closed)
      if (!channel) return null
      const { data, changes, error } = editor.get()
      const status = (slot: channelSettings.Slot) => {
        const change = changes.get(slot)
        return { sending: change?.state === "sending", failure: change?.state === "failed" ? change.reason : null }
      }
      const draft = (kind: keyof ChannelDrafts, current: string) => {
        const input = drafts[kind]
        const sync = !input || channelSettings.followDraft(input.base, input.text, current)
        return { current, sync, text: sync ? current : input.text }
      }
      const baseOf = (kind: keyof ChannelDrafts, current: string) => {
        const input = drafts[kind]
        return !input || channelSettings.followDraft(input.base, input.text, current) ? current : input.base
      }
      const settings = data && channelSettings.shown(data.settings, changes)
      const may = data?.may ?? []
      seen = channelSettings.sealedTopics(seen, channel.topic)
      const topic = draft("topic", channel.topic?.text ?? "")
      const modes = settings && channelSettings.modes(settings, may)
      return {
        title: channelTitle(channel.name), error,
        topic: { ...topic, ...topicEditor(topic.current, topic.text, settings?.topicLock ?? false, may, seen.includes(baseOf("topic", topic.current))), ...status("topic") },
        modes: modes && {
          ...modes,
          toggles: modes.toggles.map((item) => ({ ...item, ...status(item.kind) })),
          fields: modes.fields.map((field) => {
            const input = draft(field.kind, field.current ?? "")
            return { ...field, ...input, ...channelSettings.fieldEdit(field, input.text), ...status(field.kind) }
          }),
          lists: modes.lists.map((list) => ({
            ...list, entries: list.entries.map((entry) => ({ ...entry, credit: entryCredit(entry, now), ...status(entry.slot) })),
          })),
        },
        waiting: channelSettings.waiting,
      }
    },
  }
}
