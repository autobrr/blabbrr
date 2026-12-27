import type { QueryInput } from "./rune"

type Field<T> = [T] extends [boolean] ? "bool"
  : [T] extends [number] ? "u64" | "i64" | "f64"
  : [T] extends [number | null] ? "Option<u64>" | "Option<i64>"
  : [T] extends [string] ? "String"
  : [T] extends [string | null] ? "Option<String>"
  : [T] extends [readonly string[]] ? "Vec<String>"
  : undefined extends T ? "Value?"
  : "Value"

type Fields<T> = { [K in Exclude<keyof T, "kind">]-?: Field<T[K]> }

export const questions = {
  interruptedSends: {},
  beginCopy: { id: "u64" },
  finishCopy: { id: "u64", attempt: "u64", accepted: "bool" },
  copySelection: { parts: "Value" },
  draftReply: { id: "u64" },
  composer: { text: "String", prefix: "Option<String>", reply: "Value?" },
  composerPaste: { files: "Value", text: "String" },
  attachLink: { text: "String", caret: "Option<i64>", link: "String" },
  initialNetwork: { settings: "Value" },
  networkEditor: { name: "String", settings: "Value", draft: "Value", saving: "bool" },
  pingDraft: {},
  isWordList: { text: "String" },
  gate: { checking: "bool" },
  gateProblem: { lengths: "Value", same: "bool" },
  unavailable: {},
  secure: {},
  checkPassword: { lengths: "Value", same: "bool" },
  settings: { chosen: "Option<String>", split: "bool", size: "i64", device: "String", now: "i64", look: "Value?" },
  chatFont: { saved: "String", trial: "Value", now: "i64" },
  themes: { query: "String" },
  appearance: { choice: "Value", preview: "Option<String>", dark: "bool" },
  networkMenu: { id: "u64", folded: "bool" },
  orderReset: { channelsOf: "Option<u64>" },
  directChats: { drafts: "Value", view: "Value?" },
  order: { id: "u64", over: "u64" },
  searchPanel: { text: "String", place: "String", status: "Value" },
  search: { text: "String", place: "String", move: "i64" },
  site: { site: "String", hide: "bool" },
  gif: { id: "u64", link: "String", reducedMotion: "bool", inView: "bool", shown: "bool", hovered: "bool", toggle: "bool" },
  previewOptions: { id: "u64", site: "String" },
  anchor: { id: "u64" },
  conversation: { id: "u64", privateChat: "bool", name: "String", key: "String", saving: "bool" },
  nickActions: { nick: "String" },
  roomMenu: { id: "u64", collapsed: "Value?" },
  conversationDrag: { id: "u64", collapsed: "Value" },
  conversationDrop: { id: "u64", collapsed: "Value", list: "String", index: "i64" },
  deletion: { id: "u64", messages: "Option<u64>" },
  channelPanel: { id: "u64", drafts: "Value" },
  people: { filter: "String" },
  moderation: { room: "u64", nick: "String", draft: "Value?" },
  directMove: { draft: "Value", working: "bool" },
  directStep: { draft: "Value", stage: "String" },
  soju: { networks: "Value", username: "String", skipped: "Vec<String>", working: "bool" },
  sojuProgress: {},
  initialSetup: { preset: "Value" },
  setup: { draft: "Value", saving: "bool" },
  whole: { draft: "Value", key: "String" },
  wheel: { origin: "String", dx: "f64", at: "f64" },
  quiet: { room: "Option<u64>" },
  unreadTarget: { backwards: "bool" },
  conversationTarget: { collapsed: "Value", backwards: "bool" },
  jump: { query: "String", docking: "Value" },
  appendSearchFilter: { text: "String", example: "String" },
  appendMention: { text: "String", nick: "String" },
  guardDraft: { text: "String" },
  recall: { text: "String", direction: "i64" },
  emojiPicker: { query: "String", category: "i64", recent: "Vec<String>" },
  emojiEdit: { text: "String", caret: "i64", action: "Value", recent: "Vec<String>" },
  mentionTrigger: { text: "String", caret: "i64" },
  mentions: { recent: "Vec<String>", text: "String", caret: "i64", point: "Value", dismissed: "Option<String>", key: "Option<String>", plain: "bool" },
  complete: { text: "String", caret: "i64", nick: "Option<String>", previous: "Value" },
  reply: { direction: "i64", current: "Option<u64>" },
} satisfies { [K in QueryInput["kind"]]: Fields<Extract<QueryInput, { kind: K }>> }

export const bridgeQuestions = {
  messageLink: { query: "String" },
  sameServer: { left: "String", right: "String" },
  sidePanels: { width: "f64", channels: "bool", people: "bool", hasMembers: "bool" },
} satisfies Record<string, Record<string, "String" | "bool" | "f64">>
