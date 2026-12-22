import type { Buffer, BufferId, LinkPreview, NetworkStatus, Preferences, PreviewChoice } from "@/protocol"

type Chat = Pick<Buffer, "kind" | "name" | "previews">
type Wanted = Pick<Preferences, "linkPreviews">

export function quietByName(name: string): boolean {
  return name.toLowerCase().includes("announce")
}

export function usualFor(preferences: Wanted, chat: Chat): boolean {
  return preferences.linkPreviews && chat.kind !== "server" && !quietByName(chat.name)
}

export function previewsShown(preferences: Wanted, chat: Chat | undefined): boolean {
  if (chat === undefined || chat.kind === "server") {
    return false
  }
  switch (chat.previews) {
    case "on":
      return true
    case "off":
    case "unknown":
      return false
    case undefined:
      return usualFor(preferences, chat)
  }
}

type PreviewState = {
  readonly preferences: Wanted
  readonly savedPreferences: Wanted
  readonly pendingPreviews: ReadonlyMap<BufferId, PreviewChoice>
}

export function canLoadPreviews(state: PreviewState, room: Buffer | undefined): boolean {
  return room !== undefined && !state.pendingPreviews.has(room.id) && previewsShown(state.preferences, room) && previewsShown(state.savedPreferences, room)
}

export function choiceFor(preferences: Wanted, chat: Chat, shown: boolean): PreviewChoice {
  if (shown === usualFor(preferences, chat)) {
    return undefined
  }
  return shown ? "on" : "off"
}

export function withSite(sites: readonly string[], site: string): readonly string[] {
  return sites.includes(site) ? sites : [...sites, site].sort()
}

export function withoutSite(sites: readonly string[], site: string): readonly string[] {
  return sites.filter((entry) => entry !== site)
}

export type Shape = { readonly look: "words" | "thumb" | "wide" | "picture"; readonly width: number; readonly height: number }

const pictureBox = { width: 360, height: 280 }
const wideBox = { width: 360, height: 200 }

function fitted({ width, height, animated }: NonNullable<LinkPreview["picture"]>, box: typeof pictureBox) {
  const scale = Math.min(1, box.width / width, box.height / height)
  return { width: Math.max(animated ? 96 : 1, Math.round(width * scale)), height: Math.max(animated ? 60 : 1, Math.round(height * scale)) }
}

export function shapeOf(preview: LinkPreview): Shape {
  const picture = preview.picture
  if (picture === undefined) {
    return { look: "words", width: 0, height: 0 }
  }
  if (preview.kind === "image") {
    return { look: "picture", ...fitted(picture, pictureBox) }
  }
  if (picture.width >= 400 && picture.width / picture.height >= 1.3) {
    return { look: "wide", ...fitted(picture, wideBox) }
  }
  return { look: "thumb", width: 72, height: 72 }
}

type Exception = {
  readonly name: string
  readonly remove: string
  readonly target:
    | { readonly kind: "site" }
    | { readonly kind: "chat"; readonly buffer: BufferId; readonly icon: "show" | "hide"; readonly network: string; readonly description: string }
}

export function previewExceptions(sites: readonly string[], buffers: readonly Buffer[], networks: readonly NetworkStatus[]) {
  const groups: { title: string; help: string; items: Exception[] }[] = []
  if (sites.length > 0) {
    groups.push({
      title: "Sites that stay plain",
      help: "Preview again",
      items: sites.map((name) => ({ name, remove: `Preview ${name} again`, target: { kind: "site" } })),
    })
  }
  const chats: Exception[] = []
  for (const buffer of buffers) {
    if (buffer.previews === undefined || buffer.previews === "unknown" || buffer.kind === "server" || buffer.closed) continue
    const shown = buffer.previews === "on"
    chats.push({
      name: buffer.name,
      remove: `Let ${buffer.name} follow this setting`,
      target: {
        kind: "chat", buffer: buffer.id, icon: shown ? "show" : "hide",
        network: networks.find((network) => network.id === buffer.network)?.name ?? "",
        description: shown ? ", previews shown" : ", plain links",
      },
    })
  }
  if (chats.length > 0) groups.push({ title: "Chats with their own choice", help: "Follow this setting", items: chats })
  return groups
}

export function hiddenSite(preferences: Preferences, preview: LinkPreview) {
  return preferences.neverPreview.includes(preview.site)
}

export function previewMenuLabel(site: string) {
  return `Options for the preview of ${site}`
}

export type PreviewCommand = "site" | "room"

export function previewOptions(preferences: Wanted, chat: Chat, site: string) {
  if (chat.previews === "unknown") return null
  const item = (command: PreviewCommand, label: string) => ({ command, label, destructive: false })
  return {
    groups: [[item("site", `Never preview ${site}`), item("room", `Hide link previews in ${chat.name}`)]],
    undo: "Undo",
    siteNotice: `Links to ${site} stay plain now`,
    roomNotice: `Link previews are off in ${chat.name}`,
    choice: choiceFor(preferences, chat, false),
    before: chat.previews,
  }
}
