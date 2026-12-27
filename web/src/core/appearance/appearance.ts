import { choicesIn, fieldsOf, isFollowing, mergedChoices, type AppearanceChoices } from "./choices"

export type AppearanceStore = {
  readonly read: (key: string) => unknown
  readonly write: (key: string, value: unknown) => boolean
  readonly follow?: (changed: () => void) => () => void
  readonly exclusive?: (run: () => void) => Promise<void>
}

export type AppearanceAccount = {
  readonly username: string
  readonly userId: string | null
  readonly confirmed: boolean
}

export type AppearanceAnswer = "keep" | "later" | "decline"

export type AppearanceState = {
  readonly owner: number
  readonly choices: AppearanceChoices
  readonly offer: { readonly gate: boolean } | null
}

type Resume = {
  readonly tag: string
  readonly id: string | null
  readonly username: string
  readonly choices: AppearanceChoices
  readonly paint?: unknown
}

type Profile = {
  readonly choices: AppearanceChoices
  readonly held: AppearanceChoices
  readonly deferred: boolean
}

type Holder = { readonly tag: string; readonly username: string; readonly id: string | null; readonly claim: string | null }

const legacyKey = "legacy"
const retired = "retired"
const nothing: AppearanceChoices = {}
const emptyProfile: Profile = { choices: nothing, held: nothing, deferred: false }

const localKey = (site: string, username: string) => `local:${site}#${username}`

const same = (left: unknown, right: unknown) => JSON.stringify(left) === JSON.stringify(right)

function profileIn(value: unknown): Profile {
  const fields = fieldsOf(value)
  return { choices: choicesIn(fields.choices), held: choicesIn(fields.held), deferred: fields.deferred === true }
}

export function documentStore(document: Record<string, unknown>, save: (document: Record<string, unknown>) => void = () => undefined): AppearanceStore {
  const values = new Map(Object.entries(document))
  return {
    read: (key) => values.get(key) ?? null,
    write(key, value) {
      if (value === null) values.delete(key)
      else values.set(key, value)
      save(Object.fromEntries(values))
      return true
    },
  }
}

export function documentFor(site: string, document: Record<string, unknown>): Record<string, unknown> {
  return Object.fromEntries(Object.entries(document).filter(([key]) => !key.startsWith("resume:") || key === `resume:${site}`))
}

export function holding(document: Record<string, unknown>, owner: { readonly server: string; readonly username: string }, choices: AppearanceChoices): Record<string, unknown> {
  const key = localKey(owner.server, owner.username)
  const profile = profileIn(document[key])
  return { ...document, [key]: { ...profile, held: mergedChoices(profile.held, choices) } }
}

export function createAppearance(
  { site, store }: { readonly site: string; readonly store: AppearanceStore },
  changed: (state: AppearanceState) => void,
  lost: () => void,
) {
  const resumeKey = `resume:${site}`
  const profileKey = (id: string) => `user:${site}#${id}`
  const localProfile = (username: string) => localKey(site, username)

  let state: AppearanceState = { owner: 0, choices: nothing, offer: null }
  let tag: string | null = null
  let holder: Holder | null = null
  let noticed: string | null = null
  let settledHere = false

  const readResume = (): Resume | null => {
    const fields = fieldsOf(store.read(resumeKey))
    if (typeof fields.tag !== "string" || typeof fields.username !== "string") return null
    return {
      tag: fields.tag, username: fields.username, id: typeof fields.id === "string" ? fields.id : null,
      choices: choicesIn(fields.choices), paint: fields.paint,
    }
  }

  const readProfile = (key: string) => profileIn(store.read(key))

  const saveProfile = (key: string, profile: Profile) => store.write(key, same(profile, emptyProfile) ? null : profile)

  const writeProfile = (key: string, profile: Profile) => {
    if (!same(profile, readProfile(key))) saveProfile(key, profile)
  }

  const homeOf = ({ id, username }: Holder) => id === null ? localProfile(username) : profileKey(id)

  const legacyFor = ({ username }: Holder): AppearanceChoices => {
    const record = fieldsOf(store.read(legacyKey))
    const elsewhere = (typeof record.server === "string" && record.server !== site) ||
      (typeof record.username === "string" && record.username !== username)
    return elsewhere ? nothing : choicesIn(record.choices)
  }

  const waitingFor = (account: Holder): AppearanceChoices => {
    const local = readProfile(localProfile(account.username))
    return [local.held, account.id === null && account.claim === null ? nothing : local.choices].reduce(mergedChoices, legacyFor(account))
  }

  const view = (account: Holder, gating: boolean): AppearanceState => {
    const { choices, deferred } = readProfile(homeOf(account))
    return { owner: state.owner, choices, offer: settledHere || isFollowing(waitingFor(account)) ? null : { gate: gating && !deferred } }
  }

  const show = (next: AppearanceState) => {
    if (same(next, state)) return
    state = next
    changed(state)
  }

  const release = () => {
    if (tag === null) return
    tag = null
    holder = null
    settledHere = false
    state = { owner: state.owner + 1, choices: nothing, offer: null }
  }

  const holds = () => {
    const saved = readResume()
    if (tag !== null && saved?.tag === tag) {
      if (holder && holder.id !== saved.id) holder = { ...holder, id: saved.id, claim: null }
      return true
    }
    if (tag !== null) {
      const asking = state.offer?.gate
      release()
      if (asking) state = { ...state, offer: { gate: true } }
      changed(state)
      lost()
    }
    return false
  }

  const commit = (account: Holder, gating: boolean) => {
    const next = view(account, gating)
    const saved = readResume()
    if (saved && !same(saved.choices, next.choices)) store.write(resumeKey, { ...saved, choices: next.choices })
    show(next)
  }

  const refresh = () => {
    const before = noticed
    noticed = readResume()?.tag ?? null
    if (tag === null) {
      if (before !== null && before !== noticed) lost()
    } else if (holds() && holder) commit(holder, state.offer?.gate ?? false)
  }

  const identified = (account: Holder) => {
    holder = account
    const saved = readResume()
    if (saved && saved.id !== account.id) store.write(resumeKey, { ...saved, id: account.id })
  }

  const settle = (answer: AppearanceAnswer) => {
    if (!holds() || !holder) return
    const account = holder
    const waiting = waitingFor(account)
    if (!isFollowing(waiting)) {
      const next = account.claim === null ? account : { ...account, id: account.claim, claim: null }
      const home = homeOf(next)
      const profile = readProfile(home)
      if (answer === "later") {
        writeProfile(home, { ...profile, deferred: true })
      } else {
        if (saveProfile(home, { ...emptyProfile, choices: answer === "keep" ? mergedChoices(profile.choices, waiting) : profile.choices })) {
          if (next.id !== null) writeProfile(localProfile(account.username), emptyProfile)
          if (!isFollowing(legacyFor(account))) store.write(legacyKey, retired)
        } else settledHere = true
        identified(next)
      }
    }
    commit(holder, answer !== "later" && (state.offer?.gate ?? false))
  }

  return {
    state: () => state,
    resume(signedIn: boolean) {
      const saved = readResume()
      if (!saved) return
      if (!signedIn) {
        store.write(resumeKey, null)
        return
      }
      tag = saved.tag
      state = { owner: state.owner, choices: saved.choices, offer: null }
    },
    held: () => holder !== null,
    follow() {
      noticed = readResume()?.tag ?? null
      return store.follow?.(refresh)
    },
    enter({ username, userId, confirmed }: AppearanceAccount, fresh: boolean, gating: boolean) {
      const saved = readResume()
      const continued = !fresh && saved !== null &&
        (saved.id !== null && userId !== null ? saved.id === userId : saved.username === username)
      const id = (continued ? saved.id : null) ?? (confirmed ? userId : null)
      if (continued) {
        if (tag !== saved.tag) release()
        tag = saved.tag
      } else {
        release()
        tag = Date.now().toString(36) + Math.random().toString(36).slice(2)
        if (id === null) {
          const key = localProfile(username)
          const { held, choices } = readProfile(key)
          writeProfile(key, { ...emptyProfile, held: mergedChoices(held, choices) })
        }
      }
      holder = { tag, username, id, claim: null }
      state = view(holder, gating)
      const next: Resume = { tag, username, id, choices: state.choices, paint: continued ? saved.paint : undefined }
      if (!same(next, saved)) store.write(resumeKey, next)
      return state
    },
    confirm(userId: string) {
      if (!holder || holder.id !== null || !holds()) return
      const gating = state.offer?.gate ?? false
      const local = readProfile(localProfile(holder.username))
      if (gating || isFollowing(local.choices)) {
        writeProfile(localProfile(holder.username), { ...local, deferred: false })
        identified({ ...holder, id: userId, claim: null })
      } else holder = { ...holder, claim: userId }
      commit(holder, gating)
    },
    leave() {
      if (tag !== null && readResume()?.tag === tag) store.write(resumeKey, null)
      release()
      state = { ...state, offer: null }
      return state
    },
    choose(change: AppearanceChoices) {
      if (!holds() || !holder) return
      const home = homeOf(holder)
      const profile = readProfile(home)
      writeProfile(home, { ...profile, choices: mergedChoices(profile.choices, change) })
      commit(holder, state.offer?.gate ?? false)
    },
    async answer(answer: AppearanceAnswer) {
      const asked = state.owner
      const run = () => { if (asked === state.owner) settle(answer) }
      if (store.exclusive) await store.exclusive(run)
      else run()
    },
    painted(paint: unknown) {
      const saved = readResume()
      if (saved && saved.tag === tag && !same(saved.paint, paint)) store.write(resumeKey, { ...saved, paint })
    },
  }
}
