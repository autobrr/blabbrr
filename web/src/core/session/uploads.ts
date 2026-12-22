import type { Attachment, BufferId, ImageMode, OptimizedImage, UploadProgress, UploadPrompt } from "@/protocol"

import { alternatives, imageJob, originalMedia, type ImageJob } from "../media"
import { ApiError, type Api } from "../transport"
import { builtIn, receivingAddress, routeDetails, routeId, sizeLabel, unreadable, type Route } from "../uploads"
import { available, routes } from "./routes"
import type { Session, SessionOptions, SessionState } from "./session"

type Batch = { choices: Route[]; route?: Route }
type Item = {
  batch: Batch
  file: Attachment
  optimized: OptimizedImage
  mode: ImageMode | "choose"
  retry?: number
  attached: (url: string) => void
  finish: () => void
  abort?: () => void
  phase:
    | { kind: "route"; prompt: Extract<UploadPrompt, { kind: "route" }> }
    | { kind: "waiting" | "preparing" }
    | { kind: "choice"; source: Attachment; prompt: Extract<UploadPrompt, { kind: "image" }> }
    | { kind: "alternative"; source: Attachment; output: Attachment; prompt: Extract<UploadPrompt, { kind: "format" }> }
    | { kind: "ready"; output: Attachment; warnOriginal: boolean; confirmed?: boolean; failed?: boolean; prompt?: Exclude<UploadPrompt, { kind: "image" | "format" }> }
    | { kind: "sending" | "refused" | "changed"; output: Attachment }
}
type Queue = {
  items: Item[]
  failures: { progress: Extract<UploadProgress, { failure: string }>; route: Route }[]
  done: number
}

export function createUploads(
  api: Pick<Api, "upload">,
  state: () => SessionState,
  patch: (change: Partial<SessionState>) => void,
  requestFailure: () => (error: unknown) => boolean,
  refreshHosting: () => void,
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

  function approved({ local: hosting, external }: Route, save: boolean) {
    if (external) {
      const key = "blabbrr.upload." + JSON.stringify([device.site, state().username, external.version.id])
      try {
        return device.approval(key, external.version.configuration, save)
      } catch {
        return false
      }
    }
    if (hosting.status !== "enabled") return false
    const key = "blabbrr.upload." + JSON.stringify([device.site, state().username, builtIn])
    try {
      return device.approval(key, JSON.stringify([hosting.readBase, hosting.configuration]), save)
    } catch {
      return false
    }
  }

  function publish(room: BufferId, queue: Queue) {
    const uploads = new Map(state().uploads)
    const current = queue.items[0]
    const failure = queue.failures[0]?.progress
    if (current) {
      const prompt = "prompt" in current.phase ? current.phase.prompt : undefined
      uploads.set(room, { name: current.file.name, prompt, index: queue.done + 1, total: queue.done + queue.items.length })
    } else if (failure) {
      queue.done = 0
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
    return [...rooms.values()].some(queue => queue.items[0]?.phase.kind === "sending" || queue.failures.some(f => f.progress.failure !== "prepare"))
  }

  function clear() {
    if (state().imageMode || state().attachmentMenu) patch({ imageMode: null, attachmentMenu: false })
    for (const [room, queue] of rooms) drop(room, queue)
  }

  function reconcile(routesChanged: boolean) {
    const { buffers, destinations, localHosting } = state()
    const refused = routesChanged && [...rooms.values()].some(queue => queue.items[0]?.phase.kind === "changed")
    const stillValid = (route: Route) => !(refused && route.local) && available(route, state())
    for (const [room, queue] of rooms) {
      if (!buffers.some(b => b.id === room && !b.closed)) {
        const sending = queue.items[0]?.phase.kind === "sending"
        drop(room, queue)
        if (sending) patch({ notice: "Upload stopped because the chat closed. The file may already be public." })
      } else if (routesChanged) {
        const previous = queue.items[0]
        const batches = new Set(queue.items.map(item => item.batch))
        for (const batch of batches) {
          if (batch.route ? stillValid(batch.route) : batch.choices.every(stillValid)) batches.delete(batch)
        }
        if (batches.size) {
          const before = queue.items.length
          queue.items = queue.items.filter(item => {
            if (item.phase.kind === "changed" && destinations) {
              if (localHosting.limit > 0) {
                const route = { local: localHosting }
                item.batch = { route, choices: [route] }
                return true
              }
              if (localHosting.status === "checking" || localHosting.status === "full" || localHosting.status === "unavailable") return true
            }
            if (!batches.has(item.batch)) return true
            item.abort?.()
            finish(item)
            return false
          })
          if (queue.items.length < before) patch({ notice: previous?.phase.kind === "sending" && batches.has(previous.batch)
            ? "Upload settings changed. The file may already be public."
            : "Upload settings changed. Uploads were stopped." })
          publish(room, queue)
        }
        const item = queue.items[0]
        if (item && localHosting.status !== "checking") void run(room, queue, item)
      }
    }
  }

  function advance(room: BufferId, queue: Queue) {
    const item = queue.items.shift()
    if (!item) return
    finish(item)
    queue.done++
    publish(room, queue)
    const next = queue.items[0]
    if (next) void run(room, queue, next)
  }

  function preparationFailed(room: BufferId, queue: Queue, item: Item) {
    const route = item.batch.route
    if (queue.items[0] !== item || !route) return
    queue.failures.push({ route, progress: { attempt: ++attempt, name: item.file.name, failure: "prepare" } })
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
    const route = item.batch.route
    if (!route) {
      if (item.phase.kind === "waiting" || item.phase.kind === "route") {
        const choices = item.batch.choices.map(route => ({
          name: route.external?.name ?? "Built-in hosting",
          address: route.external && receivingAddress(route.external),
          detail: routeDetails(route),
          selected: routeId(route) === state().destinations?.default ? "Default" : undefined,
        }))
        const missing = !!state().destinations?.default && !choices.some(choice => choice.selected)
        const id = item.phase.kind === "route" ? item.phase.prompt.id : ++attempt
        item.phase = { kind: "route", prompt: { id, kind: "route", choices, missing } }
        publish(room, queue)
      }
      return
    }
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
    const changed = item.phase.kind === "changed"
    if (item.phase.kind === "changed" && current.limit > 0) {
      item.phase = { kind: "ready", output: item.phase.output, warnOriginal: false }
    }
    if (item.phase.kind !== "ready" || current.status === "checking") return
    if (!available(route, state())) {
      drop(room, queue)
      return
    }
    const file = item.phase.output
    if (route.local && file.size > current.limit) {
      const name = file.cleaned ? `The cleaned copy of ${item.file.name}` : item.file.name
      patch({ notice: `${name} is larger than the ${sizeLabel(current.limit)} this server takes.` })
    } else if (item.phase.prompt) {
      return
    } else if (changed || (!item.phase.confirmed && !approved(route, false))) {
      const base = current.status === "enabled" ? current.readBase : null
      item.phase.prompt = route.external
        ? { id: ++attempt, kind: "external", service: route.external.service, browser: device.browser !== false, name: route.external.name, uploadBase: receivingAddress(route.external), readBase: route.external.readBase }
        : { id: ++attempt, kind: "destination", chatServer: device.site, publicBase: base === "chat" ? device.site : base }
      publish(room, queue)
      return
    } else if (item.phase.warnOriginal) {
      item.phase.prompt = { id: ++attempt, kind: "original", name: file.name, failed: item.phase.failed }
      publish(room, queue)
      return
    } else {
      const refused = requestFailure()
      const confirmed = item.phase.confirmed
      item.phase = { kind: "sending", output: file }
      try {
        const saved = await api.upload(file, abort => { item.abort = abort }, route.local?.status === "enabled" ? route.local : undefined, route.external && {
          destination: route.external,
          current: phase => queue.items[0] === item && available(route, state()) &&
            (phase === "result" || (state().localHosting.status !== "checking" && (confirmed || approved(route, false)))),
        })
        if (queue.items[0] !== item) return
        if (item.retry !== undefined && item.retry === queue.failures[0]?.progress.attempt) queue.failures.shift()
        item.attached(saved.url)
        if (saved.notice) patch({ notice: saved.notice })
      } catch (error) {
        if (queue.items[0] !== item) return
        if (route.local && error instanceof ApiError && error.failure === "destinationChanged") {
          item.abort = undefined
          item.phase = { kind: "changed", output: file }
          refreshHosting()
          return
        }
        if (error instanceof ApiError && error.failure === "unauthorized") item.phase = { kind: "refused", output: file }
        if (refused(error)) return
        if (error instanceof ApiError && (error.failure === "rejected" || error.failure === "unauthorized")) {
          patch({ notice: uploadProblem(file.name, error) })
        } else if (route.external && error instanceof ApiError && error.failure === "outdated") {
          patch({ notice: `${file.name} was not uploaded. Update or reload blabbrr to use this destination.` })
        } else {
          const failure = error instanceof ApiError && error.failure === "publicUrlMismatch" ? "publicUrlMismatch" : "unconfirmed"
          queue.failures.push({ route, progress: { attempt: ++attempt, name: item.file.name, failure } })
        }
      }
    }
    if (queue.items[0] === item) advance(room, queue)
  }

  const attach: Session["attach"] = async (room, files, attached, retry, picked) => {
    const { auth, localHosting, buffers, destinations, synced } = state()
    const choices = synced ? routes(state()) : []
    if (!files.length || auth !== "open" || !buffers.some(b => b.id === room && !b.closed && b.kind !== "server") || !choices.length) {
      for (const file of files) file.release?.()
      if (files.length && auth === "open" && !choices.length) {
        const disabled = localHosting.status === "disabled" || localHosting.status === "legacy"
        patch({ notice: !destinations || localHosting.status === "unknown" ? "Uploads are off. Update or reload blabbrr." : localHosting.status === "checking" ? "Uploads are unavailable right now." : destinations.services.length ? "Set up an upload destination in Settings." : disabled ? "Uploads are turned off on this server." : "Uploads are unavailable right now." })
      }
      return
    }
    const existing = rooms.get(room)
    if (retry !== undefined && (files.length !== 1 || existing?.failures[0]?.progress.attempt !== retry || existing.items.length)) {
      for (const file of files) file.release?.()
      return
    }
    const override = !picked && retry === undefined && room === state().active ? state().imageMode : null
    if (override) patch({ imageMode: null })
    const { imageMode, imageFormat, imageQuality, imageEdge } = state().preferences
    const optimized = { imageFormat, imageQuality, imageEdge }
    const mode = picked || retry !== undefined ? "choose" : override ?? imageMode
    const queue: Queue = existing ?? { items: [], failures: [], done: 0 }
    rooms.set(room, queue)
    const idle = queue.items.length === 0
    const previous = retry === undefined ? undefined : queue.failures[0]?.route
    const preferred = choices.find(choice => routeId(choice) === destinations?.default)
    const missing = !!destinations?.default && !preferred
    const unsure = localHosting.status === "unknown" || !!destinations?.destinations.some(destination => unreadable(destinations, destination))
    const single = choices.length === 1 && !missing && !unsure && (!previous || available(previous, state()))
    const route = single ? choices[0] : picked || previous ? undefined : preferred
    const batch: Batch = { choices, route }
    const done = files.map(file => new Promise<void>(resolve => {
      queue.items.push({ batch, file, mode, optimized, retry, attached, finish: resolve, phase: { kind: "waiting" } })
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
    if (item.phase.kind === "route") {
      if (item.phase.prompt.id !== id) return
      if (accept === false) {
        while (queue.items[0]?.batch === item.batch) {
          const removed = queue.items.shift()
          if (removed) finish(removed)
        }
        publish(room, queue)
        if (queue.items[0]) void run(room, queue, queue.items[0])
      } else if (typeof accept === "number" && item.batch.choices[accept]) {
        item.batch.route = item.batch.choices[accept]
        item.phase = { kind: "waiting" }
        publish(room, queue)
        void run(room, queue, item)
      }
      return
    }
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
    if (item.phase.prompt.kind === "destination" || item.phase.prompt.kind === "external") {
      if (!item.batch.route) return
      item.phase.confirmed = !approved(item.batch.route, true)
    } else {
      item.phase.warnOriginal = false
    }
    item.phase.prompt = undefined
    publish(room, queue)
    void run(room, queue, item)
  }

  return { attach, cancel, answer, clear, reconcile, mayBePublic }
}

function uploadProblem(name: string, error: ApiError): string {
  if (error.status === 413 && error.message === `The server answered ${error.status}.`) {
    return `${name} was not uploaded: it is larger than the proxy in front of this server lets through.`
  }
  return `${name} was not uploaded: ${error.message.trim().replace(/[.!]+$/, "")}.`
}
