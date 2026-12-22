import { chibisafeResult, gofileRead, gofileResult, gofileUpload, guestToken, validAddress, ziplineResult, type Account, type Destination, type DestinationList, type UploadGrant } from "@/protocol"

export const s3MaxBytes = 5 * 1024 ** 3

export function receivingAddress(d: Pick<Destination, "service" | "uploadBase" | "bucket" | "addressing">) {
  if (d.service !== "s3") return d.uploadBase
  const base = normalizeOrigin(d.uploadBase)
  if (!d.bucket || !/^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/.test(d.bucket) || d.bucket.includes("..") || /^(?:[0-9]{1,3}\.){3}[0-9]{1,3}$/.test(d.bucket) || !/^https:\/\/[^/]+\/$/.test(base)) return ""
  if (d.addressing === "path") return base + d.bucket + "/"
  if (d.addressing !== "virtual" || d.bucket.includes(".") || /^https:\/\/(?:\[|[0-9.]+[:/])/.test(base)) return ""
  return "https://" + d.bucket + "." + base.slice(8)
}

export type ProviderUpload = { disposition: string } | { name: string; header: "X-API-Key" | "Authorization" | null; key: string }
export type UploadLinkResult =
  | { readonly ok: true; readonly url: string; readonly guest?: { readonly token?: string } }
  | { readonly ok: false; readonly reason: "malformed" | "publicUrlMismatch" }
  | { readonly ok: false; readonly reason: "refused"; readonly message: string }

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
        link(status: number, payload: unknown): UploadLinkResult {
          if (status !== 200 && status !== 201) return { ok: false, reason: "malformed" }
          const result = chibisafeResult.safeParse(payload)
          if (result.success && !result.data.filename.includes(grant.apiKey)) {
            return { ok: true, url: grant.readBase + result.data.filename }
          }
          return { ok: false, reason: "malformed" }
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
      readHint: "If Zipline returns links on a different address from the upload URL, enter it here. Leave blank to use the upload origin. Set any custom domain in Zipline too.",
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
        link(status: number, payload: unknown): UploadLinkResult {
          if (status !== 200) return { ok: false, reason: "malformed" }
          const result = ziplineResult.safeParse(payload)
          if (!result.success) return { ok: false, reason: "malformed" }
          const [file] = result.data.files
          if (file.name.includes(grant.token) || file.url.includes(grant.token)) return { ok: false, reason: "malformed" }
          const base = normalizeOrigin(grant.readBase)
          const url = normalizeOrigin(file.url)
          const slash = url.lastIndexOf("/")
          if (slash < "https://".length) return { ok: false, reason: "malformed" }
          const dir = url.slice(0, slash + 1)
          const leaf = url.slice(slash + 1)
          if (!leaf || leaf === "." || leaf === "..") return { ok: false, reason: "malformed" }
          if (leaf !== encodeURIComponent(file.name) && leaf !== encodeURIComponent(file.name.replace(/\.[^.]+$/, ""))) {
            return { ok: false, reason: "malformed" }
          }
          if (!validAddress(dir) || /\/(?:api|dashboard)(?:\/|$)/i.test(url.slice("https://".length))) {
            return { ok: false, reason: "malformed" }
          }
          const prefix = /^https:\/\/[^/]+\/$/.test(base) && dir === base + "u/" ? base + "u/" : base
          if (dir !== prefix) return { ok: false, reason: "publicUrlMismatch" }
          return { ok: true, url: file.url }
        },
      }
    },
    authError: "check the Zipline token in Settings",
    fileError: "Zipline refused this file or file type",
  },
  {
    id: "s3", label: "S3", linkType: "Direct link",
    linkHint: "Anyone with the direct link can open the file before Send. The bucket owner controls expiry.",
    sizeError: "S3 accepts up to 5 GiB per upload. Your bucket may allow less",
    form: {
      optionalRead: false, placeholder: "Credentials saved", clear: "Clear saved keys",
      uploadHint: "Enter the HTTPS endpoint without the bucket name or path.",
      readHint: "Enter the public address where the bucket serves files.",
      editHint: "Changing the bucket, region, addressing or either URL clears credentials and resets approval.",
      secret: "Secret access key", secretHint: "blabbrr encrypts the keys. Only the server needs the secret access key.",
      missing: "Credentials required", unreadable: "Replace unreadable credentials",
      required: "Enter the access key ID and secret access key.", invalid: "Check the credentials for spaces or invalid characters.",
      moved: "Save the new bucket settings first, then edit the destination to add credentials.",
    },
    request(grant: UploadGrant, _name: string, destination: Destination) {
      if (grant.service !== "s3") return
      const base = receivingAddress(destination)
      if (!base || !grant.putUrl.startsWith(base)) return
      const match = /^([A-Z2-7]{26,}(?:\.[a-z0-9]{2,5})?)\?[^#\s]+$/.exec(grant.putUrl.slice(base.length))
      if (!match?.[1] || !/[?&]X-Amz-Signature=/.test(grant.putUrl)) return
      const link = grant.readBase + match[1]
      return {
        url: grant.putUrl, provider: { disposition: grant.disposition },
        link(status: number): UploadLinkResult {
          return status === 200 ? { ok: true, url: link } : { ok: false, reason: "malformed" }
        },
      }
    },
    authError: "check the bucket credentials, region and permissions in Settings",
    fileError: "the bucket refused this file",
  },
  {
    id: "gofile", label: "Gofile", linkType: "Download page",
    linkHint: "Each upload creates a separate public folder with no guaranteed lifetime. Anyone with the link can open the Gofile download page before Send.",
    sizeError: "check the Gofile upload limit",
    form: {
      fixedAddresses: true, optionalRead: false, placeholder: "", clear: "Reset guest account",
      uploadHint: "No API key required. Each file gets a public download page with no guaranteed lifetime. Signed-in devices share an encrypted guest token that the server operator can access.",
      readHint: "", editHint: "The next upload starts a new guest account for all your devices. Old files stay on Gofile.", secret: "", secretHint: "",
      missing: "Ready", unreadable: "Reset unreadable guest account",
      required: "", invalid: "", moved: "",
    },
    request(grant: UploadGrant, name: string, destination: Destination) {
      if (grant.service !== "gofile" || (!grant.token && destination.credential !== "none")) return
      const token = grant.token
      const { authError, sizeError, fileError } = this
      return {
        url: gofileUpload + "uploadfile",
        provider: { name, header: token ? "Authorization" : null, key: token ? "Bearer " + token : "" } satisfies ProviderUpload,
        link(status: number, payload: unknown): UploadLinkResult {
          const code = payload && typeof payload === "object" && "status" in payload ? payload.status : null
          if (code === "error-limits") return { ok: false, reason: "refused", message: "Gofile storage is full" }
          if (code === "error-rateLimit" || status === 429) return { ok: false, reason: "refused", message: "Gofile is busy. Try again later" }
          if (code === "error-token" || status === 401) return { ok: false, reason: "refused", message: token ? authError : fileError }
          if (status === 413) return { ok: false, reason: "refused", message: sizeError }
          if (status === 400 || status === 403 || status === 415) return { ok: false, reason: "refused", message: fileError }
          if (status !== 200) return { ok: false, reason: "malformed" }
          const result = gofileResult.safeParse(payload)
          if (!result.success) return { ok: false, reason: "malformed" }
          const { downloadPage: url, parentFolderCode, guestToken: returned } = result.data.data
          if (url !== gofileRead + parentFolderCode || (token && url.includes(token)) ||
              (typeof returned === "string" && returned && url.includes(returned))) return { ok: false, reason: "malformed" }
          if (token) return { ok: true, url }
          return { ok: true, url, guest: { token: guestToken.safeParse(returned).data } }
        },
      }
    },
    authError: "Gofile rejected the guest account. In Settings → Uploads, edit the destination, select Reset guest account, save and try again",
    fileError: "Gofile refused the file",
  },
] as const

export function uploadService(id: string) {
  return uploadServices.find(service => service.id === id)
}

export type Hosting = NonNullable<Account["localHosting"]> | { status: "checking" | "legacy"; limit: number }
export type Route = { local: Hosting; external?: undefined } | { external: Destination; local?: undefined }

export function usable(list: DestinationList, d: Destination) {
  const ready = d.service === "gofile"
    ? d.credential !== "unreadable" && d.uploadBase === gofileUpload && d.readBase === gofileRead
    : d.credential === "saved"
  return d.allowed && ready && !!uploadService(d.service) && list.services.includes(d.service) &&
    validAddress(d.uploadBase) && validAddress(receivingAddress(d)) && validAddress(d.readBase)
}

export function unreadable(list: DestinationList, d: Destination) {
  const missingKey = d.credential === "none" && d.service !== "gofile" && !!uploadService(d.service)
  return d.allowed && list.services.includes(d.service) && !missingKey && !usable(list, d)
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
