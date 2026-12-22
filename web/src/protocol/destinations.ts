import { z } from "zod"

import { guestToken } from "./providers.ts"
import { known, strict } from "./values.ts"

export const secretState = known(["none", "saved", "unreadable"], "unreadable")

const version = z.object({ id: z.string().regex(/^[\w-]+$/), configuration: z.string().min(1), credential: z.string().min(1) })
const endpoint = z.object({ version, uploadBase: z.string(), readBase: z.string() })
export const gofileUpload = "https://upload.gofile.io/"
export const gofileRead = "https://gofile.io/d/"
export const uploadGrant = strict(z.union([
  endpoint.extend({ service: z.literal("s3"), putUrl: z.string(), expiresIn: z.number().int().positive(), disposition: z.string().regex(/^(?:inline|attachment); [ -~]+$/) }),
  endpoint.extend({ service: z.literal("chibisafe").default("chibisafe"), apiKey: z.string().min(1) }),
  endpoint.extend({ service: z.literal("gofile"), uploadBase: z.literal(gofileUpload), readBase: z.literal(gofileRead), token: guestToken.optional() }),
  endpoint.extend({ service: z.literal("zipline"), token: z.string().regex(/^[!-~]+$/) }),
]))
export type UploadGrant = z.infer<typeof uploadGrant>

export const destination = endpoint.extend({
  bucket: z.string().optional(), region: z.string().optional(), addressing: z.string().optional(),
  name: z.string(), service: z.string(), allowed: z.boolean(), credential: secretState,
})
export const destinationList = z.object({ default: z.string().optional(), services: z.array(z.string()), destinations: z.array(destination) })
export type DestinationList = z.infer<typeof destinationList>
export type Destination = z.infer<typeof destination>
export type UploadVersion = z.infer<typeof version>
export type DestinationChange = Pick<Destination, "service" | "uploadBase" | "readBase" | "bucket" | "region" | "addressing"> & { name?: string; version?: UploadVersion; apiKey?: string; accessKeyId?: string; sessionToken?: string }

export function sameVersion(a: UploadVersion, b: UploadVersion) {
  return a.id === b.id && a.configuration === b.configuration && a.credential === b.credential
}

export function validAddress(base: string) {
  return /^https:\/\/(?:[a-z0-9.-]+|\[(?:[a-f0-9:]+|::ffff:\d+(?:\.\d+){3})\])(?::[0-9]+)?\/(?:[\w.~-]+\/)*$/i.test(base) &&
    !/\/\.{1,2}\//.test(base) && URL.canParse(base)
}
