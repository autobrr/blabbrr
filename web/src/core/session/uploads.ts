import type { Attachment, BufferId, ImageMode, OptimizedImage, UploadProgress, UploadPrompt } from "@/protocol"

import { alternatives, imageJob, originalMedia, type ImageJob } from "../media"
import { ApiError, type Api } from "../transport"
import type { Session, SessionOptions, SessionState } from "./session"

type Hosting = SessionState["localHosting"]
type Item = {
  file: Attachment
  optimized: OptimizedImage
  mode: ImageMode | "choose"
  retry?: number
  attached: (url: string) => void
  finish: () => void
  abort?: () => void
  phase:
    | { kind: "waiting" | "preparing" }
    | { kind: "choice"; source: Attachment; prompt: Extract<UploadPrompt, { kind: "image" }> }
    | { kind: "alternative"; source: Attachment; output: Attachment; prompt: Extract<UploadPrompt, { kind: "format" }> }
    | { kind: "ready"; output: Attachment; warnOriginal: boolean; confirmed?: boolean; failed?: boolean; prompt?: Exclude<UploadPrompt, { kind: "image" | "format" }> }
    | { kind: "sending" | "refused"; output: Attachment }
}
type Queue = {
  destination: Hosting
  items: Item[]
  failures: Extract<UploadProgress, { failure: string }>[]
  done: number
}

function sameDestination(saved: Hosting, current: Hosting) {
  return current.limit > 0 && saved.status === current.status &&
    (saved.status !== "enabled" || current.status !== "enabled" || saved.readBase === current.readBase)
}

export function createUploads(
  api: Pick<Api, "upload">,
  state: () => SessionState,
  patch: (change: Partial<SessionState>) => void,
  requestFailure: () => (error: unknown) => boolean,
  { uploadDevice: device, prepareUpload: prepare = file => Promise.resolve(file), image }: SessionOptions,
  newTag: () => string,
) {
  let attempt = 0
  const rooms = new Map<BufferId, Queue>()

  let processing = Promise.resolve()

  function convert(item: Item, file: Attachment, job: ImageJob) {
    let cancelled = false
    item.abort = () => { cancelled = true }
    const result = processing.then(() => {
      if (!image || cancelled) throw Error("Image unavailable")
      return image(file, job, abort => { item.abort = abort })
    })
    processing = result.then(() => undefined, () => undefined)
    return result
  }

  function approved(hosting: Hosting, save: boolean) {
    if (hosting.status !== "enabled") return false
    const key = "blabbrr.upload." + JSON.stringify([device.site, state().username, "built-in"])
    try {
      return device.approval(key, hosting.readBase, save)
    } catch {
      return false
    }
  }

  function publish(room: BufferId, queue: Queue) {
    const uploads = new Map(state().uploads)
    const current = queue.items[0]
    const failure = queue.failures[0]
    if (current) {
      const prompt = "prompt" in current.phase ? current.phase.prompt : undefined
      uploads.set(room, { name: current.file.name, prompt, index: queue.done + 1, total: queue.done + queue.items.length })
    } else if (failure) {
      uploads.set(room, failure)
    } else {
      rooms.delete(room)
      uploads.delete(room)
    }
    patch({ uploads })
  }

  function finish(item: Item) {
    if ("output" in item.phase && item.phase.output !== item.file) item.phase.output.release?.()
    item.file.release?.()
    item.finish()
  }

  function drop(room: BufferId, queue: Queue) {
    rooms.delete(room)
    for (const item of queue.items.splice(0)) {
      item.abort?.()
      finish(item)
    }
    queue.failures.length = 0
    publish(room, queue)
  }

  function mayBePublic() {
    return [...rooms.values()].some(queue => queue.items[0]?.phase.kind === "sending" || queue.failures.some(f => f.failure === "unconfirmed"))
  }

  function clear() {
    if (state().imageMode || state().attachmentMenu) patch({ imageMode: null, attachmentMenu: false })
    for (const [room, queue] of rooms) drop(room, queue)
  }

  function reconcile() {
    const { buffers, localHosting } = state()
    for (const [room, queue] of rooms) {
      if (!buffers.some(b => b.id === room && !b.closed)) {
        const sending = queue.items[0]?.phase.kind === "sending"
        drop(room, queue)
        if (sending) patch({ notice: "Upload stopped because the chat closed. The file may already be public." })
      } else if (localHosting.status !== "checking") {
        const item = queue.items[0]
        if (!sameDestination(queue.destination, localHosting)) {
          drop(room, queue)
          if (item) patch({ notice: item.phase.kind === "sending"
            ? "Upload settings changed. The file may already be public."
            : "Upload settings changed. Uploads were stopped." })
        } else if (item) {
          void run(room, queue, item)
        }
      }
    }
  }

  function advance(room: BufferId, queue: Queue) {
    const item = queue.items.shift()
    if (!item) return
    finish(item)
    queue.done = queue.items.length ? queue.done + 1 : 0
    publish(room, queue)
    const next = queue.items[0]
    if (next) void run(room, queue, next)
  }

  function preparationFailed(room: BufferId, queue: Queue, item: Item) {
    if (queue.items[0] !== item) return
    queue.failures.push({ attempt: ++attempt, name: item.file.name, failure: "prepare" })
    advance(room, queue)
  }

  async function prepareImage(room: BufferId, queue: Queue, item: Item, source: Attachment) {
    item.phase = { kind: "preparing" }
    const job = imageJob(source, item.mode, item.optimized)
    if (job && image) {
      let reason: Extract<UploadPrompt, { kind: "format" }>["reason"] | undefined
      try {
        let output = await convert(item, source, job)
        let alternative: OptimizedImage["imageFormat"] | undefined
        if (typeof output === "string" && job.format !== "probe") {
          reason = output
          for (const format of alternatives(job.format, reason)) {
            if (queue.items[0] !== item) return
            output = await convert(item, source, { format, edge: job.edge, quality: item.optimized.imageQuality })
            if (typeof output !== "string") {
              alternative = format
              break
            }
          }
        }
        if (typeof output === "string") throw Error("No cleaned format available")
        if (queue.items[0] !== item) {
          if (output !== source) output.release?.()
          return
        }
        if (job.format === "probe") {
          item.phase = { kind: "choice", source, prompt: { id: ++attempt, kind: "image", name: source.name, optimized: item.optimized } }
          publish(room, queue)
          return
        }
        if (!output.size) {
          output.release?.()
          throw Error("Empty image")
        }
        const format = alternative ?? job.format
        const type = `image/${format}` as const
        const cleaned = { ...output, name: newTag() + "." + format, type, cleaned: type }
        if (reason && alternative) {
          const prompt = { id: ++attempt, kind: "format", name: source.name, reason, requested: job.format, alternative } as const
          item.phase = { kind: "alternative", source, output: cleaned, prompt }
          publish(room, queue)
          return
        }
        item.phase = { kind: "ready", output: cleaned, warnOriginal: false }
      } catch {
        if (reason === "transparent") {
          preparationFailed(room, queue, item)
          return
        }
        if (queue.items[0] !== item) return
        item.phase = { kind: "ready", output: source, warnOriginal: true, failed: true }
      } finally {
        item.abort = undefined
      }
    } else {
      item.phase = { kind: "ready", output: source, warnOriginal: originalMedia(source) }
    }
    void run(room, queue, item)
  }

  async function run(room: BufferId, queue: Queue, item: Item) {
    if (state().localHosting.status === "checking") return
    if (item.phase.kind === "waiting") {
      item.phase = { kind: "preparing" }
      let output: Attachment
      try {
        output = await prepare(item.file, abort => { item.abort = abort })
      } catch {
        preparationFailed(room, queue, item)
        return
      }
      if (queue.items[0] !== item) {
        if (output !== item.file) output.release?.()
        return
      }
      item.abort = undefined
      return prepareImage(room, queue, item, output)
    }
    const current = state().localHosting
    if (item.phase.kind !== "ready" || current.status === "checking") return
    if (!sameDestination(queue.destination, current)) {
      drop(room, queue)
      return
    }
    const file = item.phase.output
    if (file.size > current.limit) {
      const name = file.cleaned ? `The cleaned copy of ${item.file.name}` : item.file.name
      patch({ notice: `${name} is larger than the ${sizeLabel(current.limit)} this server takes.` })
    } else if (item.phase.prompt) {
      return
    } else if (!item.phase.confirmed && !approved(current, false)) {
      const base = current.status === "enabled" ? current.readBase : null
      item.phase.prompt = { id: ++attempt, kind: "destination", chatServer: device.site, publicBase: base === "chat" ? device.site : base }
      publish(room, queue)
      return
    } else if (item.phase.warnOriginal) {
      item.phase.prompt = { id: ++attempt, kind: "original", name: file.name, failed: item.phase.failed }
      publish(room, queue)
      return
    } else {
      const refused = requestFailure()
      item.phase = { kind: "sending", output: file }
      try {
        const saved = await api.upload(file, abort => { item.abort = abort }, current.status === "enabled" ? current.readBase : undefined)
        if (queue.items[0] !== item) return
        if (item.retry !== undefined && item.retry === queue.failures[0]?.attempt) queue.failures.shift()
        item.attached(saved.url)
      } catch (error) {
        if (queue.items[0] !== item) return
        if (error instanceof ApiError && error.failure === "unauthorized") item.phase = { kind: "refused", output: file }
        if (refused(error)) return
        if (error instanceof ApiError && (error.failure === "rejected" || error.failure === "unauthorized")) {
          patch({ notice: uploadProblem(file.name, error) })
        } else {
          queue.failures.push({ attempt: ++attempt, name: item.file.name, failure: "unconfirmed" })
        }
      }
    }
    if (queue.items[0] === item) advance(room, queue)
  }

  const attach: Session["attach"] = async (room, files, attached, retry, picked) => {
    const { auth, localHosting, buffers } = state()
    if (!files.length || auth !== "open" || !buffers.some(b => b.id === room && !b.closed && b.kind !== "server") || localHosting.limit <= 0) {
      for (const file of files) file.release?.()
      if (files.length && auth === "open" && localHosting.limit <= 0) {
        const disabled = localHosting.status === "disabled" || localHosting.status === "legacy"
        patch({ notice: disabled ? "Uploads are turned off on this server." : "Uploads are unavailable right now." })
      }
      return
    }
    const existing = rooms.get(room)
    if (retry !== undefined && (files.length !== 1 || existing?.failures[0]?.attempt !== retry || existing.items.length)) {
      for (const file of files) file.release?.()
      return
    }
    const override = !picked && retry === undefined && room === state().active ? state().imageMode : null
    if (override) patch({ imageMode: null })
    const { imageMode, imageFormat, imageQuality, imageEdge } = state().preferences
    const optimized = { imageFormat, imageQuality, imageEdge }
    const mode = picked || retry !== undefined ? "choose" : override ?? imageMode
    const queue: Queue = existing ?? { destination: localHosting, items: [], failures: [], done: 0 }
    rooms.set(room, queue)
    const idle = queue.items.length === 0
    const done = files.map(file => new Promise<void>(resolve => {
      queue.items.push({ file, mode, optimized, retry, attached, finish: resolve, phase: { kind: "waiting" } })
    }))
    publish(room, queue)
    const first = queue.items[0]
    if (idle && first) void run(room, queue, first)
    await Promise.all(done)
  }

  function cancel(room: BufferId) {
    const queue = rooms.get(room)
    if (!queue) return
    const item = queue.items[0]
    if (item) {
      item.abort?.()
      if (item.phase.kind === "sending") patch({ notice: "Upload cancelled. The file may already be public." })
      advance(room, queue)
    } else {
      queue.failures.shift()
      publish(room, queue)
    }
  }

  const answer: Session["answerUpload"] = (room, id, accept) => {
    const queue = rooms.get(room)
    const item = queue?.items[0]
    if (!queue || !item) return
    if (item.phase.kind === "choice") {
      if (item.phase.prompt.id !== id) return
      if (accept === false) advance(room, queue)
      else if (typeof accept === "string") {
        item.mode = accept
        void prepareImage(room, queue, item, item.phase.source)
        publish(room, queue)
      }
      return
    }
    if (item.phase.kind === "alternative") {
      const { source, output, prompt } = item.phase
      if (prompt.id !== id) return
      if (accept === false) {
        advance(room, queue)
        return
      }
      if (accept === true) {
        item.phase = { kind: "ready", output, warnOriginal: false }
      } else if (accept === "original" && prompt.reason === "unavailable") {
        output.release?.()
        item.phase = { kind: "ready", output: source, warnOriginal: true }
      } else return
      publish(room, queue)
      void run(room, queue, item)
      return
    }
    if (typeof accept !== "boolean" || item.phase.kind !== "ready" || item.phase.prompt?.id !== id) return
    if (!accept) {
      advance(room, queue)
      return
    }
    if (item.phase.prompt.kind === "destination") {
      approved(queue.destination, true)
      item.phase.confirmed = true
    } else {
      item.phase.warnOriginal = false
    }
    item.phase.prompt = undefined
    publish(room, queue)
    void run(room, queue, item)
  }

  return { attach, cancel, answer, clear, reconcile, mayBePublic }
}

const megabyte = 1 << 20

function sizeLabel(bytes: number): string {
  return bytes >= megabyte ? `${Math.floor(bytes / megabyte)} MB` : `${bytes} bytes`
}

function uploadProblem(name: string, error: ApiError): string {
  if (error.status === 413 && error.message === `The server answered ${error.status}.`) {
    return `${name} was not uploaded: it is larger than the proxy in front of this server lets through.`
  }
  return `${name} was not uploaded: ${error.message.trim().replace(/[.!]+$/, "")}.`
}
