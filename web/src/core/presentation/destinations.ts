import { validAddress, type Destination, type DestinationChange, type DestinationList } from "@/protocol"

export type DestinationDraft = {
  saved?: Destination
  name: string
  uploadBase: string
  readBase: string
  apiKey: string
  clear: boolean
}

function destinationDraft(saved?: Destination): DestinationDraft {
  return { saved, name: saved?.name ?? "", uploadBase: saved?.uploadBase ?? "", readBase: saved?.readBase ?? "", apiKey: "", clear: false }
}

const address = (value: string) => value.trim().replace(/\/?$/, "/")

export function destinationChange(draft: DestinationDraft): DestinationChange {
  const { saved, clear } = draft
  const name = draft.name.trim()
  const uploadBase = address(draft.uploadBase)
  const readBase = address(draft.readBase)
  const apiKey = draft.apiKey.trim()
  if (!name || Array.from(name).length > 80) throw Error("Enter a name of up to 80 characters.")
  if (!validAddress(uploadBase) || !validAddress(readBase)) throw Error("Enter two HTTPS addresses without credentials, queries or fragments.")
  const moved = saved && (uploadBase !== saved.uploadBase || readBase !== saved.readBase)
  if (moved && apiKey) throw Error("Save the new addresses first, then edit the destination to add a key.")
  if (!saved && !apiKey) throw Error("Enter an upload-only API key.")
  if (apiKey && /[^!-~]/.test(apiKey)) throw Error("Check the API key for spaces or invalid characters.")
  return { version: saved?.version, service: "chibisafe", name: saved?.name === name ? undefined : name, uploadBase, readBase, apiKey: moved ? undefined : clear ? "" : apiKey || undefined }
}

export function destinationPanel(list: DestinationList) {
  const add = list.services.includes("chibisafe")
  if (!add && !list.destinations.length) return null
  return {
    title: "Destinations", newTitle: "Add Chibisafe", editTitle: "Edit destination", placeholder: "Key saved",
    initial: destinationDraft(),
    add: add ? "Add a destination" : null,
    hint: list.destinations.length ? "Chibisafe sets file size limits and expiry. Links open files directly." : "No upload destinations yet. Add one to share files from this device.",
    edit: "Edit", remove: "Remove", confirm: "Remove destination?", cancel: "Cancel", save: "Save", clear: "Clear saved key",
    fields: [
      { id: "name", label: "Name" },
      { id: "uploadBase", label: "Upload URL", hint: "Enter the Chibisafe v7 base address. Leave off /api/v1/upload." },
      { id: "readBase", label: "Public file URL", hint: "Use the base address for public file links.", editHint: "Changing either URL clears the key and resets approval." },
      { id: "apiKey", label: "Upload-only API key", hint: "blabbrr encrypts the key. The server operator and signed-in devices can access it." },
    ] as const,
    rows: list.destinations.map(saved => ({
      draft: destinationDraft(saved), ready: saved.allowed && saved.credential === "saved",
      status: saved.uploadBase + " · " + (!saved.allowed ? "Disabled by server" : saved.credential === "saved" ? "Ready" : saved.credential === "none" ? "API key required" : "Replace unreadable key"),
    })),
  }
}
