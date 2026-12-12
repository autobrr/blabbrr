import type { Buffer, LinkPreview, Preferences, PreviewChoice } from "@/protocol"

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
      return false
    case undefined:
      return usualFor(preferences, chat)
  }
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

function fitted(width: number, height: number, box: { readonly width: number; readonly height: number }): { width: number; height: number } {
  const scale = Math.min(1, box.width / width, box.height / height)
  return { width: Math.max(1, Math.round(width * scale)), height: Math.max(1, Math.round(height * scale)) }
}

export function shapeOf(preview: LinkPreview): Shape {
  const picture = preview.picture
  if (picture === undefined) {
    return { look: "words", width: 0, height: 0 }
  }
  if (preview.kind === "image") {
    return { look: "picture", ...fitted(picture.width, picture.height, pictureBox) }
  }
  if (picture.width >= 400 && picture.width / picture.height >= 1.3) {
    return { look: "wide", ...fitted(picture.width, picture.height, wideBox) }
  }
  return { look: "thumb", width: 72, height: 72 }
}

export function previewException(buffer: Buffer) {
  return buffer.previews !== undefined && buffer.kind !== "server" && !buffer.closed
}

export function hiddenSite(preferences: Preferences, preview: LinkPreview) {
  return preferences.neverPreview.includes(preview.site)
}

export function previewMenuLabel(site: string) {
  return `Options for the preview of ${site}`
}

export type PreviewCommand = "site" | "room"

export function previewOptions(preferences: Wanted, chat: Chat, site: string) {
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
