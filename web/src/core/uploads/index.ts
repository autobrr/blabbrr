import { validAddress, type Account, type Destination, type DestinationList, chibisafeResult, ziplineResult, type UploadGrant } from "@/protocol"

export type ProviderUpload = { name: string; header: "X-API-Key" | "Authorization"; key: string }

function normalizeOrigin(url: string) {
  return url.replace(/^https:\/\/[a-z0-9.:[\]-]+\//i, origin => origin.toLowerCase().replace(/:443\/$/, "/"))
}

export const uploadServices = [
  {
    id: "chibisafe", label: "Chibisafe", linkType: "Direct link",
    linkHint: "The service operator and anyone with a direct link can open the file before Send.",
    sizeError: "the file exceeds the service’s size limit",
    form: {
      optionalRead: false, placeholder: "Key saved", clear: "Clear saved key",
      uploadHint: "Enter the Chibisafe v7 base address. Leave off /api/v1/upload.",
      readHint: "Use the base address for public file links.",
      editHint: "Changing either URL clears the key and resets approval.",
      secret: "Upload-only API key", secretHint: "blabbrr encrypts the key. The server operator and signed-in devices can access it.",
      missing: "API key required", unreadable: "Replace unreadable key",
      required: "Enter an upload-only API key.", invalid: "Check the API key for spaces or invalid characters.",
      moved: "Save the new addresses first, then edit the destination to add a key.",
    },
    request(grant: UploadGrant, name: string) {
      if (grant.service !== "chibisafe") return
      return {
        url: grant.uploadBase + "api/v1/upload",
        provider: { name, header: "X-API-Key", key: grant.apiKey } satisfies ProviderUpload,
        link(status: number, payload: unknown) {
          if (status !== 200 && status !== 201) return
          const result = chibisafeResult.safeParse(payload)
          if (result.success && !result.data.filename.includes(grant.apiKey)) return grant.readBase + result.data.filename
        },
      }
    },
    authError: "check the upload key in Settings",
    fileError: "the service refused the file",
  },
  {
    id: "zipline", label: "Zipline", linkType: "Link may open a preview",
    linkHint: "The service operator and anyone with a link can open the file before Send. Zipline links can open a preview page.",
    sizeError: "check the Zipline file size limit and remaining storage",
    form: {
      optionalRead: true, placeholder: "Token saved", clear: "Clear saved token",
      uploadHint: "Enter the Zipline base address. Leave off /api/upload.",
      readHint: "Leave blank to use the upload origin. Configure any custom domain in Zipline too.",
      editHint: "Changing either URL clears the token and resets approval.",
      secret: "Token", secretHint: "A token grants full account access. Use a dedicated, limited account. The server operator and signed-in devices can access the encrypted token.",
      missing: "Token required", unreadable: "Replace unreadable token",
      required: "Enter a Zipline token.", invalid: "Check the token for spaces or invalid characters.",
      moved: "Save the new addresses first, then edit the destination to add a token.",
    },
    request(grant: UploadGrant, name: string) {
      if (grant.service !== "zipline") return
      return {
        url: grant.uploadBase + "api/upload",
        provider: { name, header: "Authorization", key: grant.token } satisfies ProviderUpload,
        link(status: number, payload: unknown) {
          if (status !== 200) return
          const result = ziplineResult.safeParse(payload)
          if (!result.success) return
          const [file] = result.data.files
          if (file.name.includes(grant.token) || file.url.includes(grant.token)) return
          const base = normalizeOrigin(grant.readBase)
          const url = normalizeOrigin(file.url)
          if (!url.startsWith(base) || /\/(?:api|dashboard)(?:\/|$)/i.test(url.slice("https://".length))) return
          const prefix = /^https:\/\/[^/]+\/$/.test(base) && url.startsWith(base + "u/") ? base + "u/" : base
          const leaf = url.slice(prefix.length)
          if (!leaf || leaf === "." || leaf === "..") return
          if (leaf !== encodeURIComponent(file.name) && leaf !== encodeURIComponent(file.name.replace(/\.[^.]+$/, ""))) return
          return file.url
        },
      }
    },
    authError: "check the Zipline token in Settings",
    fileError: "Zipline refused this file or file type",
  },
] as const

export function uploadService(id: string) {
  return uploadServices.find(service => service.id === id)
}

export type Hosting = NonNullable<Account["localHosting"]> | { status: "checking" | "legacy"; limit: number }
export type Route = { local: Hosting; external?: undefined } | { external: Destination; local?: undefined }

export function usable(list: DestinationList, d: Destination) {
  return d.allowed && d.credential === "saved" && !!uploadService(d.service) && list.services.includes(d.service) &&
    validAddress(d.uploadBase) && validAddress(d.readBase)
}

export const builtIn = "built-in"

export function routeId(route: Route) {
  return route.external?.version.id ?? builtIn
}

export function routeDetails(route: Route) {
  if (route.external) {
    const service = uploadService(route.external.service)
    return [service?.label, service?.linkType].join(" · ")
  }
  return `${sizeLabel(route.local.limit)} · Direct link · No automatic expiry`
}

export function sizeLabel(bytes: number): string {
  const megabyte = 1 << 20
  return bytes >= megabyte ? `${Math.floor(bytes / megabyte)} MB` : `${bytes} bytes`
}
