import type { LinkPreview } from "@/protocol"

export type ViewerCommand = "zoom" | "fit" | "download" | "browser" | "more" | "close" | "image" | "link" | "details"

type Item = { readonly command: ViewerCommand; readonly label: string; readonly destructive: false }

const item = (command: ViewerCommand, label: string): Item => ({ command, label, destructive: false })

const extensions: Readonly<Record<string, string>> = { "image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp" }
const known = new Set(["png", "apng", "jpg", "jpeg", "gif", "webp"])

function decoded(part: string) {
  try {
    return decodeURIComponent(part)
  } catch {
    return ""
  }
}

function lastPathPart(link: string) {
  const path = link.replace(/^[a-z][a-z\d+.-]*:\/\/[^/?#]*/i, "").split(/[?#]/)[0] ?? ""
  return path.split("/").findLast((part) => part !== "") ?? ""
}

export function pictureName(link: string, type: string | undefined): string {
  let name = decoded(lastPathPart(link)).replaceAll(/[\\/:*?"<>|\p{Cc}]/gu, "").trim()
  if (name === "" || name === "." || name === "..") name = "image"
  const extension = type === undefined ? undefined : extensions[type]
  const dot = name.lastIndexOf(".")
  const current = dot > 0 ? name.slice(dot + 1).toLowerCase() : ""
  if (extension !== undefined && !known.has(current)) name = `${name}.${extension}`
  return name
}

export function byteSize(bytes: number): string {
  if (bytes < 1024) return bytes === 1 ? "1 byte" : `${bytes} bytes`
  const units = ["KB", "MB", "GB"]
  let value = bytes / 1024
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  const shown = value < 10 ? value.toFixed(1).replace(/\.0$/, "") : String(Math.round(value))
  return `${shown} ${units[unit]}`
}

export type ImageViewer = NonNullable<ReturnType<typeof imageViewer>>

export function imageViewer(preview: LinkPreview) {
  const picture = preview.picture
  if (preview.kind !== "image" || picture === undefined) return undefined
  const file = pictureName(preview.link, picture.type)
  const details = [file, ...(picture.bytes === undefined ? [] : [byteSize(picture.bytes)]), `${picture.width} × ${picture.height}`]
  return {
    label: `${file} from ${preview.site}`,
    file,
    animated: picture.animated,
    width: picture.width,
    height: picture.height,
    tools: [item("zoom", "Zoom in"), item("download", "Download"), item("browser", "Open in browser"), item("more", "More")],
    zoomed: item("fit", "Zoom out"),
    close: item("close", "Close"),
    menu: [[item("image", "Copy image"), item("link", "Copy link")], [item("details", "View details")]],
    details,
    notices: {
      image: "Image copied.",
      link: "Link copied.",
      imageFailed: "Could not copy the image.",
      linkFailed: "Could not copy the link.",
      saveFailed: `Could not save ${file}.`,
    },
  }
}
