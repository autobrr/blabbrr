import { z } from "zod"

export const guestToken = z.string().regex(/^[!-~]+$/)
export const gofileResult = z.object({
  status: z.literal("ok"),
  data: z.object({ downloadPage: z.string(), parentFolderCode: z.string().regex(/^[a-zA-Z0-9]{8}$/), guestToken: z.unknown().optional() }),
})
export const chibisafeResult = z.object({ filename: z.string().regex(/^[a-z0-9_-][a-z0-9_.-]*$/i) })
const filename = z.string().min(1).regex(/^[^/\\\p{Cc}\p{Cs}]+$/u).refine(name => !/%[0-9a-f]{2}/i.test(name))
export const ziplineResult = z.object({ files: z.tuple([z.object({ name: filename, url: z.string() })]) })
