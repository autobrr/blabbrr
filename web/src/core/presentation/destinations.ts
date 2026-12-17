import { validAddress, type Destination, type DestinationChange, type DestinationList, type UploadVersion } from "@/protocol"

import { builtIn, routeDetails, usable, type Hosting, uploadService, uploadServices } from "../uploads"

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

type DestinationRow = {
  name: string
  draft?: DestinationDraft
  editable: boolean
  status: string
  selected: boolean
  target?: UploadVersion
}

function destinationRows(list: DestinationList, local?: Hosting) {
  const rows: DestinationRow[] = []
  const current = list.default
  if (local?.status === "enabled" && local.configuration && current !== undefined) {
    rows.push({
      name: "Built-in hosting", editable: false, selected: current === builtIn,
      status: routeDetails({ local }),
      target: { id: builtIn, configuration: local.configuration, credential: "" },
    })
  }
  if (local?.status === "full" || local?.status === "unavailable") {
    rows.push({
      name: "Built-in hosting", editable: false, selected: current === builtIn,
      status: local.status === "full" ? "Storage full" : "Unavailable",
    })
  }
  for (const saved of list.destinations) {
    const service = uploadService(saved.service)
    const editable = saved.allowed && !!service && list.services.includes(saved.service)
    const ready = usable(list, saved)
    const problem = !editable ? "Disabled by server" : saved.credential === "none" ? service.form.missing
      : saved.credential === "unreadable" ? service.form.unreadable : "Unavailable"
    rows.push({
      name: saved.name, draft: destinationDraft(saved.service, saved), editable,
      status: ready ? routeDetails({ external: saved })
        : [service?.label ?? saved.service, problem].join(" · "),
      selected: current === saved.version.id,
      target: ready && current !== undefined ? saved.version : undefined,
    })
  }
  return rows
}

function destinationHint(rows: DestinationRow[], current?: string) {
  const ready = rows.filter(row => row.target)
  if (current && !ready.some(row => row.selected)) {
    return ready.length ? "Your default destination is unavailable. Choose a new default or pick a destination each time."
      : "Your default destination is unavailable."
  }
  if (!rows.length) return "No upload destinations yet. Add one to share files from this device."
  if (current === undefined) return "Each service sets file limits and expiry."
  if (!ready.length) return "No destinations are ready to receive files."
  if (current) return "Pasted and dropped files use the default on all your devices. The paperclip lets you choose once."
  if (ready.length === 1) return "With no default, pasted and dropped files use the only available destination. Set a default to keep using it when you add others."
  return "Choose where pasted and dropped files go on all your devices. Until you set a default, blabbrr asks each time."
}

export function destinationPanel(list: DestinationList, local?: Hosting) {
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
  const rows = destinationRows(list, local)
  if (!forms.length && !rows.length && !list.default) return null
  const hint = destinationHint(rows, list.default)
  return {
    title: "Destinations", newTitle: forms.length === 1 && forms[0] ? "Add " + forms[0].label : "Add a destination",
    forms, serviceLabel: "Upload service", add: forms.length ? "Add a destination" : null,
    hint: rows.some(row => row.editable) && list.default !== undefined ? hint + " External services set their own limits and expiry." : hint,
    edit: "Edit", remove: "Remove", confirm: "Remove destination?", cancel: "Cancel", save: "Save",
    setDefault: "Set as default", selected: "Default", rows,
  }
}
