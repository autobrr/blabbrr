import { gofileRead, gofileUpload, validAddress, type Destination, type DestinationChange, type DestinationList } from "@/protocol"

import { receivingAddress, uploadService, uploadServices } from "../uploads"

export type DestinationDraft = {
  saved?: Destination
  service: string
  name: string
  uploadBase: string
  readBase: string
  bucket: string
  region: string
  addressing: string
  accessKeyId: string
  sessionToken: string
  apiKey: string
  clear: boolean
}

const address = (value: string) => value.trim().replace(/\/?$/, "/")
const origin = (base: string) => base.slice(0, base.indexOf("/", "https://".length) + 1)

function destinationDraft(service: string, saved?: Destination): DestinationDraft {
  const uploadBase = saved?.uploadBase ?? (service === "gofile" ? gofileUpload : "")
  const readBase = saved?.readBase ?? (service === "gofile" ? gofileRead : "")
  return {
    bucket: saved?.bucket ?? "", region: saved?.region ?? "", addressing: saved?.addressing ?? "path",
    accessKeyId: "", sessionToken: "",
    service, saved, name: saved?.name ?? "", uploadBase, apiKey: "", clear: false,
    readBase: uploadService(service)?.form.optionalRead && readBase === origin(uploadBase) ? "" : readBase,
  }
}

export function destinationChange(draft: DestinationDraft): DestinationChange {
  const { saved, clear, service } = draft
  const form = uploadService(service)?.form
  if (!form || (saved && saved.service !== service)) throw Error("Check the destination in Settings.")
  const name = draft.name.trim()
  const uploadBase = address(draft.uploadBase)
  const readBase = form.optionalRead && !draft.readBase.trim() ? origin(uploadBase) : address(draft.readBase)
  const apiKey = draft.apiKey.trim()
  if (!name || Array.from(name).length > 80) throw Error("Enter a name of up to 80 characters.")
  if (!validAddress(uploadBase) || !validAddress(readBase)) throw Error("Enter HTTPS addresses without credentials, queries or fragments.")
  const change: DestinationChange = { version: saved?.version, service, name: saved?.name === name ? undefined : name, uploadBase, readBase }
  if (service === "s3") {
    change.bucket = draft.bucket.trim()
    change.region = draft.region.trim()
    change.addressing = draft.addressing
    if (!receivingAddress(change) || !/^[a-z0-9][a-z0-9-]{0,62}$/.test(change.region)) throw Error("Check the endpoint, bucket, region and addressing style.")
    const accessKeyId = draft.accessKeyId.trim()
    const sessionToken = draft.sessionToken.trim()
    if (accessKeyId || apiKey || sessionToken) {
      if (!accessKeyId || !apiKey) throw Error(form.required)
      if (/[^!-~]/.test(accessKeyId + sessionToken)) throw Error(form.invalid)
      change.accessKeyId = accessKeyId
      change.sessionToken = sessionToken || undefined
    }
  }
  const moved = saved && (uploadBase !== saved.uploadBase || readBase !== saved.readBase ||
    change.bucket !== saved.bucket || change.region !== saved.region || change.addressing !== saved.addressing)
  if (moved && apiKey) throw Error(form.moved)
  if (!saved && form.secret.length > 0 && !apiKey) throw Error(form.required)
  if (apiKey && /[^!-~]/.test(apiKey)) throw Error(form.invalid)
  change.apiKey = moved ? undefined : clear ? "" : apiKey || undefined
  return change
}

type DestinationField = {
  id: Exclude<keyof DestinationDraft, "service" | "saved" | "clear">
  label: string
  hint?: string
  editHint?: string
  choices?: Record<string, string>
  optional?: boolean
  secret?: boolean
  clear?: boolean
}

function destinationFields({ id, form }: typeof uploadServices[number]): DestinationField[] {
  const fixed = "fixedAddresses" in form && form.fixedAddresses
  const fields: DestinationField[] = [{ id: "name", label: "Name" }]
  if (!fixed) {
    fields.push({ id: "uploadBase", label: id === "s3" ? "S3 endpoint URL" : "Upload URL", hint: form.uploadHint })
    if (id === "s3") fields.push(
      { id: "bucket", label: "Bucket", hint: "Use a lowercase name without dots for virtual-hosted buckets." },
      { id: "addressing", label: "Addressing style", choices: { path: "Path", virtual: "Virtual-hosted" } },
      { id: "region", label: "Region", hint: "Use auto for R2." },
    )
    fields.push({ id: "readBase", label: form.optionalRead ? "Public file URL (optional)" : "Public file URL", optional: form.optionalRead, hint: form.readHint, editHint: form.readHint + " " + form.editHint })
  }
  if (id === "s3") fields.push({ id: "accessKeyId", label: "Access key ID", hint: "Use a key limited to uploads on this bucket.", secret: true, clear: true })
  if (form.secret.length > 0) fields.push({ id: "apiKey", label: form.secret, hint: form.secretHint, secret: true, clear: id !== "s3" })
  if (id === "s3") fields.push({ id: "sessionToken", label: "Session token (optional)", secret: true, hint: "Signed upload URLs include the access key ID and any session token." })
  return fields
}

export function destinationPanel(list: DestinationList) {
  const forms = uploadServices.filter(service => list.services.includes(service.id)).map(service => {
    const { id, label, form } = service
    return {
      id, label, editTitle: "Edit " + label, initial: destinationDraft(id),
      placeholder: form.placeholder + ". Type to replace it.", clear: form.clear,
      note: "fixedAddresses" in form ? form.uploadHint : undefined,
      resetHint: "fixedAddresses" in form ? form.editHint : undefined,
      fields: destinationFields(service),
    }
  })
  if (!forms.length && !list.destinations.length) return null
  return {
    title: "Destinations", newTitle: forms.length === 1 && forms[0] ? "Add " + forms[0].label : "Add a destination",
    forms, serviceLabel: "Upload service", add: forms.length ? "Add a destination" : null,
    hint: list.destinations.length ? "Each service sets file limits and expiry." : "No upload destinations yet. Add one to share files from this device.",
    edit: "Edit", remove: "Remove", confirm: "Remove destination?", cancel: "Cancel", save: "Save",
    rows: list.destinations.map(saved => {
      const service = uploadService(saved.service)
      const editable = saved.allowed && !!service && list.services.includes(saved.service)
      const status = !editable ? "Disabled by server" : saved.credential === "saved" ? "Ready" : saved.credential === "none" ? service.form.missing : service.form.unreadable
      return {
        draft: destinationDraft(saved.service, saved), editable,
        status: [service?.label ?? saved.service, receivingAddress(saved), status].join(" · "),
      }
    }),
  }
}
