import { validAddress, type Destination, type DestinationChange, type DestinationList } from "@/protocol"

import { uploadService, uploadServices } from "../uploads"

export type DestinationDraft = {
  saved?: Destination
  service: string
  name: string
  uploadBase: string
  readBase: string
  apiKey: string
  clear: boolean
}

const address = (value: string) => value.trim().replace(/\/?$/, "/")
const origin = (base: string) => base.slice(0, base.indexOf("/", "https://".length) + 1)

function destinationDraft(service: string, saved?: Destination): DestinationDraft {
  const uploadBase = saved?.uploadBase ?? ""
  const readBase = saved?.readBase ?? ""
  return {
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
  const moved = saved && (uploadBase !== saved.uploadBase || readBase !== saved.readBase)
  if (moved && apiKey) throw Error(form.moved)
  if (!saved && !apiKey) throw Error(form.required)
  if (apiKey && /[^!-~]/.test(apiKey)) throw Error(form.invalid)
  return { version: saved?.version, service, name: saved?.name === name ? undefined : name, uploadBase, readBase, apiKey: moved ? undefined : clear ? "" : apiKey || undefined }
}

export function destinationPanel(list: DestinationList) {
  const forms = uploadServices.filter(service => list.services.includes(service.id)).map(({ id, label, form }) => ({
    id, label, editTitle: "Edit " + label, initial: destinationDraft(id),
    placeholder: form.placeholder + ". Type to replace it.", clear: form.clear,
    fields: [
      { id: "name", label: "Name" },
      { id: "uploadBase", label: "Upload URL", hint: form.uploadHint },
      { id: "readBase", label: form.optionalRead ? "Public file URL (optional)" : "Public file URL", optional: form.optionalRead, hint: form.readHint, editHint: form.readHint + " " + form.editHint },
      { id: "apiKey", label: form.secret, hint: form.secretHint },
    ] as const,
  }))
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
        status: [service?.label ?? saved.service, saved.uploadBase, status].join(" · "),
      }
    }),
  }
}
