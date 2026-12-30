import type { DestinationDraft, directMove, networkEditor, networkSetup, sojuSetup } from "@/core/presentation"
import type { Api, SojuLogin } from "@/core/transport"
import type { QuoteMode } from "@/protocol"

export type DialogApi = Omit<Api, "saveDestination" | "editNetwork" | "addNetwork" | "moveSoju" | "importSoju" | "search" | "closeChats"> & {
  saveDestination: (draft: DestinationDraft) => Promise<void>
  search: (text: string, scope: number | null, before: number | null, refreshReads: number) => ReturnType<Api["search"]>
  moveSoju: (draft: directMove.Draft) => Promise<void>
  findSoju: (login: SojuLogin) => Promise<void>
  submitSoju: (login: SojuLogin, draft: sojuSetup.Draft) => Promise<void>
  retrySoju: (network: number) => Promise<void>
  openConversation: (room: number, command: string) => Promise<void>
  addNetwork: (draft: networkSetup.Draft) => Promise<void>
  editNetwork: (id: number, draft: networkEditor.Draft) => Promise<boolean>
}

type Rust<T> = [T] extends [number] ? "u64"
  : [T] extends [number | null] ? "Option<u64>"
  : [T] extends [boolean] ? "bool"
  : [T] extends [QuoteMode] ? "QuoteMode"
  : [T] extends [string | undefined] ? "String"
  : [T] extends [readonly number[]] ? "Vec<u64>"
  : [T] extends [readonly string[]] ? "Vec<String>"
  : [T] extends [SojuLogin] ? "SojuLogin"
  : [T] extends [directMove.Draft] ? "DirectDraft"
  : [T] extends [sojuSetup.Draft] ? "SojuDraft"
  : [T] extends [networkSetup.Draft] ? "SetupDraft"
  : [T] extends [networkEditor.Draft] ? "Box<NetworkDraft>"
  : "Value"

type Args<T> = T extends [infer Head, ...infer Rest] ? [Rust<Head>, ...Args<Rest>] : []
type Internal = "secure" | "storage" | "previewCleanup" | "confirmCleanup" | "cleanupStatus" | "previewRetention" | "setChannelType" | "saveLogging" | "confirmRetention" | "setupState" | "support" | "awaitSupport" | "serverVersion" | "setUp" | "signIn" | "checkOperatorTransport" | "signInOperator" | "page" | "send" | "markMentionsRead" | "readMentions" | "markRead" | "reportActivity" | "orderBuffers" | "moveConversation" | "pinConversation" | "muteFor" | "members" | "channelSettings" | "sojuNetworks" | "previewSoju" | "moveFromSoju" | "planMove" | "startMove" | "preferences" | "shareAppearance" | "changeAppearance" | "mentionWords" | "saveMentionWords" | "previewMentions" | "upload"
type PhoneMethod = "pushKey" | "savePushDevice" | "dropPushDevice"
export type DialogMethod = Exclude<keyof DialogApi, Internal>

export const calls = {
  saveDestination: ["SaveDestination", "Value"],
  setUploadDefault: ["SetUploadDefault", "Value"],
  removeDestination: ["RemoveDestination", "Value"],
  openConversation: ["OpenConversation", "u64", "String"],
  me: ["CheckSession"],
  signOut: ["Logout"],
  changePassword: ["Password", "String", "String"],
  moderate: ["Moderate", "u64", "Value"],
  bookmark: ["Bookmark", "u64", "bool"],
  markUnread: ["MarkUnread", "u64", "u64"],
  muteBuffer: ["MuteRoom", "u64", "bool"],
  choosePreviews: ["Previews", "u64", "String"],
  excludeMentions: ["ExcludeMentions", "u64", "bool"],
  linkPreview: ["Preview", "u64", "String"],
  setRelay: ["Relay", "u64", "String", "bool"],
  replyPlan: ["Reply", "u64", "QuoteMode"],
  search: ["Search", "String", "Option<u64>", "Option<u64>", "u64"],
  presets: ["Presets"],
  addNetwork: ["Create", "SetupDraft"],
  networkSettings: ["Network", "u64"],
  editNetwork: ["Edit", "u64", "Box<NetworkDraft>"],
  setConnected: ["Connect", "u64", "bool"],
  muteNetwork: ["Mute", "u64", "bool"],
  orderNetworks: ["Order", "Vec<u64>"],
  resetConversations: ["ResetConversations", "Option<u64>"],
  removeNetwork: ["Remove", "u64"],
  deletionSize: ["DeletionSize", "u64"],
  deleteConversation: ["DeleteConversation", "u64"],
  findSoju: ["Soju", "SojuLogin"],
  reviewSoju: ["ReviewSoju", "SojuLogin", "String", "String"],
  moveSoju: ["MoveSoju", "DirectDraft"],
  submitSoju: ["SubmitSoju", "SojuLogin", "SojuDraft"],
  retrySoju: ["RetrySoju", "u64"],
  bringOldMessages: ["OldMessages", "u64"],
  changePreferences: ["Preferences", "Value"],
} satisfies { [K in Exclude<DialogMethod, PhoneMethod>]: [string, ...Args<Parameters<DialogApi[K]>>] }
