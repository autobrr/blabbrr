import type { Api } from "@/core/transport"

type Rust<T> = [T] extends [number] ? "u64"
  : [T] extends [number | null] ? "Option<u64>"
  : [T] extends [boolean] ? "bool"
  : [T] extends [string | undefined] ? "String"
  : [T] extends [readonly number[]] ? "Vec<u64>"
  : [T] extends [readonly string[]] ? "Vec<String>"
  : "Value"

type Args<T> = T extends [infer Head, ...infer Rest] ? [Rust<Head>, ...Args<Rest>] : []
type Internal = "me" | "setupState" | "setUp" | "signIn" | "page" | "send" | "markRead"
type BrowserPush = "pushKey" | "savePushDevice" | "dropPushDevice"
export type DialogMethod = Exclude<keyof Api, Internal | BrowserPush>

export const calls = {
  signOut: ["Logout"],
  changePassword: ["Password", "String", "String"],
  members: ["Members", "u64"],
  channelSettings: ["Settings", "u64"],
  moderate: ["Moderate", "u64", "Value"],
  muteBuffer: ["MuteRoom", "u64", "bool"],
  choosePreviews: ["Previews", "u64", "String"],
  linkPreview: ["Preview", "u64", "String"],
  setRelay: ["Relay", "u64", "String", "bool"],
  replyPlan: ["Reply", "u64", "String"],
  search: ["Search", "String", "Option<u64>", "Option<u64>"],
  presets: ["Presets"],
  addNetwork: ["Create", "Value"],
  networkSettings: ["Network", "u64"],
  editNetwork: ["Edit", "u64", "Value"],
  setConnected: ["Connect", "u64", "bool"],
  muteNetwork: ["Mute", "u64", "bool"],
  orderNetworks: ["Order", "Vec<u64>"],
  removeNetwork: ["Remove", "u64"],
  sojuNetworks: ["Soju", "Value"],
  importSoju: ["Import", "Value", "Vec<String>"],
  changePreferences: ["Preferences", "Value"],
  mentionWords: ["Words"],
  saveMentionWords: ["SaveWords", "Vec<String>"],
  previewMentions: ["Matches", "Vec<String>"],
} satisfies { [K in DialogMethod]: [string, ...Args<Parameters<Api[K]>>] }
