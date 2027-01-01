export type Needs = Readonly<Record<string, readonly string[]>>

export const featureNeeds = {
  "search-zone": ["search.4"],
  "mention-controls": ["excludeMentions"],
  "conversation-order": ["moveConversation"],
  "conversation-reset": ["resetConversations"],
  "conversation-pins": ["pinConversation"],
  "user-identity": [],
  "conversation-close": ["closeChats"],
  "shared-appearance": ["shareAppearance", "preferences"],
  "shared-appearance-edits": ["changeAppearance"],
  "soju-history": ["importSoju.2", "bringOldMessages"],
  "soju-move": ["planMove", "startMove"],
  "soju-setup": ["previewSoju", "moveFromSoju"],
  margin: ["changePreferences.0.statusMessages=margin"],
  activity: ["reportActivity", "changePreferences.0.alertTiming"],
} as const satisfies Needs

export type Feature = keyof typeof featureNeeds

export type Support = { readonly [Name in Feature]: boolean }

type Use = { readonly feature: string; readonly method: string; readonly path: readonly string[]; readonly choice: string | undefined }

function readUse(feature: string, use: string): Use {
  const [, target = "", choice] = /^([^=]+)(?:=(.*))?$/.exec(use) ?? []
  const [method = "", ...path] = target.split(".")
  return { feature, method, path, choice }
}

function carries(value: unknown, [part, ...rest]: readonly string[], choice: string | undefined): boolean {
  if (part === undefined) return value !== undefined && (choice === undefined || value === choice || JSON.stringify(value) === choice)
  if (typeof value !== "object" || value === null) return false
  return Object.entries(value).some(([key, entry]) => (part === "*" || key === part) && carries(entry, rest, choice))
}

export function featureGate(needs: Needs, refusal: (waiting: boolean) => Error) {
  const uses = Object.entries(needs).flatMap(([feature, calls]) => calls.map((use) => readUse(feature, use)))
  let listed: readonly string[] | null = null
  let waiting = false
  const supports = (feature: string) => !waiting && (listed === null || listed.includes(feature))
  const refuses = (method: string, args: readonly unknown[]) =>
    uses.some((use) => use.method === method && !supports(use.feature) && carries(args, use.path, use.choice))
  const support = (features: readonly string[] | null): Support => {
    listed = features
    waiting = false
    return Object.fromEntries(Object.keys(needs).map((feature) => [feature, supports(feature)])) as Support
  }
  const guard = <Methods extends object>(methods: Methods): Methods => {
    const guarded = Object.entries(methods).filter(([method]) => uses.some((use) => use.method === method)).map(([method, call]) => {
      const send = call as (...args: readonly unknown[]) => Promise<unknown>
      return [method, async (...args: readonly unknown[]) => {
        if (refuses(method, args)) throw refusal(waiting)
        return send(...args)
      }]
    })
    return { ...methods, ...Object.fromEntries(guarded) as Partial<Methods> }
  }
  const awaitSupport = () => { waiting = true }
  return { refuses, support, awaitSupport, waiting: () => waiting, guard }
}
