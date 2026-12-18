import type { ImageMode, OptimizedImage, UploadProgress } from "@/protocol"

import { uploadService } from "../uploads"

import { imageFormats } from "./controls.ts"

export const attachment = {
  label: "Attach a file",
  hint: "Attach a file, or paste or drop one",
} as const

export type { UploadProgress }

const modes = [
  { mode: "optimized", label: "Optimized" },
  { mode: "resolution", label: "Original resolution" },
  { mode: "original", label: "Original file" },
] as const

export function optimizedLabel({ imageFormat, imageQuality, imageEdge }: OptimizedImage) {
  const quality = imageFormat === "png" ? "" : ` quality ${imageQuality}`
  return `${imageFormats[imageFormat]}${quality}, up to ${imageEdge} px`
}

export function nextImage(mode: ImageMode) {
  return { note: `Next paste or drop here uses ${modes.find(choice => choice.mode === mode)?.label} for images.`, cancel: "Cancel" }
}

export function uploadDialog(progress: UploadProgress | null, menu = false) {
  if (menu) return {
    routes: [], original: null, id: 0, title: "Attach files", action: "Choose files", cancel: "Cancel", choices: modes, details: [],
    warning: "Choose files from your device or pick a mode for images in your next paste or drop in this chat.",
  }
  if (!progress || !("prompt" in progress) || !progress.prompt) return null
  const prompt = progress.prompt
  const actions = { routes: [], original: null, id: prompt.id, cancel: "Cancel", choices: [] }
  if (prompt.kind === "route") return {
    ...actions, title: "Choose an upload destination", action: "",
    warning: [
      prompt.missing ? "Your default destination is unavailable. Choose where to upload this batch." : "This choice applies to this batch only.",
      prompt.choices.some(choice => choice.address) && "Each service sets limits and expiry.",
    ].filter(Boolean).join(" "), details: [],
    routes: prompt.choices,
  }
  if (prompt.kind === "external") return {
    ...actions, title: "Upload to this service?", action: "Allow uploads",
    warning: [
      uploadService(prompt.service)?.linkHint,
      prompt.service === "s3"
        ? "The hosting service sets upload limits and sees your IP address."
        : "The service sets expiry and limits and sees your IP address.",
      prompt.browser && "Your browser may also reveal your chat host.",
    ].filter(Boolean).join(" "),
    details: [{ label: "Destination", value: prompt.name }, { label: "Upload URL", value: prompt.uploadBase }, { label: prompt.service === "gofile" ? "Page URL prefix" : "Public file URL", value: prompt.readBase }],
  }
  if (prompt.kind === "image") return {
    ...actions, title: "Upload this image?", action: "", choices: modes,
    warning: `Optimized uses ${optimizedLabel(prompt.optimized)}. Original resolution uses lossless PNG. Both remove metadata and use the SDR image for HDR photos. Original file keeps metadata.`,
    details: [{ label: "File", value: prompt.name }],
  }
  if (prompt.kind === "format") {
    const transparent = prompt.reason === "transparent"
    const alternative = imageFormats[prompt.alternative]
    const copy = prompt.alternative === "png" ? "PNG" : "lossy " + alternative
    return {
      ...actions, title: transparent ? "Save transparent image as PNG?" : "Use another image format?",
      action: "Use " + alternative, original: transparent ? null : "Original file",
      warning: transparent ? "JPEG cannot keep transparent areas. A cleaned PNG keeps them."
        : `This device couldn’t save a ${imageFormats[prompt.requested]} image. You can use a cleaned ${copy} copy. Original file opens a warning before you upload.`,
      details: [{ label: "File", value: prompt.name }],
    }
  }
  if (prompt.kind === "original") {
    return {
      ...actions, title: "Upload original file?", action: "Original file",
      warning: (prompt.failed ? "blabbrr couldn’t clean this image safely. " : "") + "The original can reveal your location, filename and device data. blabbrr doesn’t remove metadata.",
      details: [{ label: "File", value: prompt.name }],
    }
  }
  const legacy = prompt.publicBase === null ? "blabbrr cannot verify the public file address on this older server. " : ""
  return {
    ...actions, title: "Upload to this server?", action: "Allow uploads",
    warning: legacy + "The server operator and anyone with a direct link can open the file before Send posts the link to IRC. Files have no automatic expiry.",
    details: prompt.chatServer === prompt.publicBase ? [{ label: "Chat and files", value: prompt.chatServer }] : [
      { label: "Chat server", value: prompt.chatServer },
      { label: "Public file URL", value: prompt.publicBase === null ? "Unverified" : prompt.publicBase + "uploads/" },
    ],
  }
}

export function uploadNote(progress: UploadProgress, compact = false): string {
  if ("failure" in progress) {
    if (progress.failure === "prepare") return `Couldn’t prepare ${progress.name}. Choose the file again.`
    if (progress.failure === "publicUrlMismatch") {
      return `Zipline accepted ${progress.name}, but the link did not match the Public file URL. The file can already be public. Update the Public file URL in Settings.`
    }
    const warning = `${progress.name} may be public.`
    return compact ? warning : `Couldn’t confirm the upload of ${progress.name}. It may be public.`
  }
  if (progress.prompt) return "Waiting for approval"
  return progress.total === 1
    ? `Uploading ${progress.name}…`
    : `Uploading ${progress.name} (${progress.index} of ${progress.total})…`
}

export function insertLink(text: string, caret: number, link: string): { text: string; caret: number } {
  const at = Math.max(0, Math.min(Math.trunc(caret), text.length))
  const before = text.slice(0, at)
  const after = text.slice(at)
  const lead = before === "" || /\s$/.test(before) ? "" : " "
  const trail = /^\s/.test(after) ? "" : " "
  const start = `${before}${lead}${link}${trail}`
  return { text: start + after, caret: start.length }
}
