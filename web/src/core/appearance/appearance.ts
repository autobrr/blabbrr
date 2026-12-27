import { choiceFor, choiceOf, choicesIn, fieldsOf, filteredChoices, isFollowing, mergedChoices, remainingChoices, sameChoices, type AppearanceChoices, type AppearanceSetting } from "./choices"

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

export type AppearanceSharing = "ready" | "pending" | "failed" | "saved" | "conflict" | "shared" | "saving" | "unsaved"

export type AppearanceScope = "device" | "shared"

export type AppearanceEdit = { readonly owner: number; readonly userId: string; readonly choices: AppearanceChoices }

export type AppearanceShare = { readonly owner: number; readonly userId: string; readonly choices: AppearanceChoices; readonly repeated: boolean }

export type AppearanceState = {
  readonly owner: number
  readonly choices: AppearanceChoices
  readonly own: AppearanceChoices
  readonly sharing: AppearanceSharing | null
  readonly offer: { readonly gate: boolean } | null
}

type Resume = {
  readonly tag: string
  readonly id: string | null
  readonly username: string
  readonly choices: AppearanceChoices
  readonly defaults?: AppearanceChoices
  readonly paint?: unknown
}

type Profile = {
  readonly choices: AppearanceChoices
  readonly held: AppearanceChoices
  readonly deferred: boolean
  readonly sent?: readonly AppearanceChoices[]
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
  const sent = Array.isArray(fields.sent) ? fields.sent.map(choicesIn) : []
  return { choices: choicesIn(fields.choices), held: choicesIn(fields.held), deferred: fields.deferred === true, ...(sent.length ? { sent } : {}) }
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
  { site, store, shown }: { readonly site: string; readonly store: AppearanceStore; readonly shown: (choices: AppearanceChoices) => AppearanceChoices },
  changed: (state: AppearanceState) => void,
  lost: () => void,
) {
  const resumeKey = `resume:${site}`
  const profileKey = (id: string) => `user:${site}#${id}`
  const publishedKey = (id: string) => `published:${site}#${id}`
  const localProfile = (username: string) => localKey(site, username)

  const signedOut = { choices: nothing, own: nothing, sharing: null, offer: null }
  let state: AppearanceState = { owner: 0, ...signedOut }
  let tag: string | null = null
  let holder: Holder | null = null
  let noticed: string | null = null
  let settledHere = false
  let known: AppearanceChoices | null | undefined
  let attempt: Extract<AppearanceSharing, "pending" | "failed" | "saved" | "conflict"> | null = null
  let editable = false
  let sending: AppearanceEdit | null = null
  let queued = nothing
  let unsaved = nothing

  const readResume = (): Resume | null => {
    const fields = fieldsOf(store.read(resumeKey))
    if (typeof fields.tag !== "string" || typeof fields.username !== "string") return null
    return {
      tag: fields.tag, username: fields.username, id: typeof fields.id === "string" ? fields.id : null,
      choices: choicesIn(fields.choices), paint: fields.paint, ...("defaults" in fields ? { defaults: choicesIn(fields.defaults) } : {}),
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

  const sharing = (account: Holder) => {
    if (known === undefined || account.id === null) return null
    if (attempt || known === null) return attempt ?? "ready"
    if (sending) return "saving"
    return editable && !isFollowing(unsaved) ? "unsaved" : "shared"
  }

  const editing = () => holder !== null && holder.id !== null && editable && !!known && attempt !== "pending"

  const localChoices = (account: Holder, choices: AppearanceChoices, defaults?: AppearanceChoices) => {
    if (defaults || account.id === null) return choices
    const published = choicesIn(store.read(publishedKey(account.id)))
    return isFollowing(published) ? choices : mergedChoices(published, choices)
  }

  const view = (account: Holder, gating: boolean, defaults: AppearanceChoices | undefined): { readonly next: AppearanceState; readonly saved: AppearanceChoices } => {
    const profile = readProfile(homeOf(account))
    const own = localChoices(account, profile.choices, defaults)
    const pending = defaults ? mergedChoices(sending?.choices ?? nothing, queued) : nothing
    return {
      saved: mergedChoices(defaults ?? nothing, own),
      next: {
        owner: state.owner, choices: [pending, own].reduce(mergedChoices, defaults ?? nothing), own, sharing: sharing(account),
        offer: settledHere || isFollowing(waitingFor(account)) ? null : { gate: gating && !profile.deferred },
      },
    }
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
    known = undefined
    attempt = null
    editable = false
    sending = null
    queued = nothing
    unsaved = nothing
    state = { owner: state.owner + 1, ...signedOut }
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

  const dropLocal = (account: Holder) => {
    const { choices } = readProfile(homeOf(account))
    const follows = (setting: AppearanceSetting) => choiceFor(choices, setting) === undefined
    queued = filteredChoices(queued, follows)
    unsaved = filteredChoices(unsaved, follows)
  }

  const commit = (account: Holder, gating: boolean) => {
    dropLocal(account)
    const resume = readResume()
    const { next, saved } = view(account, gating, resume?.defaults)
    if (resume && !same(resume.choices, saved)) store.write(resumeKey, { ...resume, choices: saved })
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

  const learn = (defaults: AppearanceChoices | null) => {
    known = defaults
    const saved = readResume()
    if (!saved) return
    const { defaults: before, ...rest } = saved
    if (before && defaults ? sameChoices(before, defaults) : !before && !defaults) return
    store.write(resumeKey, defaults ? { ...rest, defaults } : rest)
  }

  const keepCopy = (id: string, defaults: AppearanceChoices) => {
    const key = publishedKey(id)
    if (!sameChoices(choicesIn(store.read(key)), defaults)) store.write(key, isFollowing(defaults) ? null : defaults)
  }

  const conclude = (account: Holder, published: AppearanceChoices | null) => {
    const { sent: _, ...profile } = readProfile(homeOf(account))
    if (published && account.id !== null) keepCopy(account.id, known ?? published)
    writeProfile(homeOf(account), published ? { ...profile, choices: remainingChoices(profile.choices, published) } : profile)
    attempt = attempt && (published ? "saved" : "conflict")
  }

  const reconcile = (account: Holder, defaults: AppearanceChoices) => {
    const { sent } = readProfile(homeOf(account))
    if (sent) conclude(account, sent.some((earlier) => sameChoices(earlier, defaults)) ? defaults : null)
    else if (attempt === "failed") attempt = null
  }

  const answers = ({ owner }: { readonly owner: number }) => owner === state.owner && holds()

  const keepHere = (account: Holder, choices: AppearanceChoices) => {
    const profile = readProfile(homeOf(account))
    writeProfile(homeOf(account), { ...profile, choices: mergedChoices(choices, profile.choices) })
  }

  const nextEdit = (account: Holder) => {
    dropLocal(account)
    if (sending || account.id === null || isFollowing(queued)) return null
    sending = { owner: state.owner, userId: account.id, choices: queued }
    queued = nothing
    return sending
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
        if (saveProfile(home, { ...profile, held: nothing, deferred: false, choices: answer === "keep" ? mergedChoices(profile.choices, waiting) : profile.choices })) {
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
      state = { ...state, ...signedOut, choices: saved.choices }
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
      const defaults = continued || (saved !== null && saved.id !== null && saved.id === userId) ? saved.defaults : undefined
      const entered = view(holder, gating, defaults)
      state = entered.next
      const next: Resume = {
        tag, username, id, choices: entered.saved, paint: continued ? saved.paint : undefined,
        ...(defaults ? { defaults } : {}),
      }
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
    heard(defaults: AppearanceChoices | null | undefined, edits = false) {
      if (!holds() || !holder) return
      editable = edits
      if (defaults === undefined) known = undefined
      else {
        const mayBeInFlight = attempt === "pending" || (attempt === null && known !== undefined)
        learn(defaults)
        unsaved = defaults ? remainingChoices(unsaved, defaults) : nothing
        if (defaults && holder.id !== null && store.read(publishedKey(holder.id)) !== null) keepCopy(holder.id, defaults)
        if (defaults === null) {
          keepHere(holder, queued)
          queued = nothing
          if (attempt === "saved" || attempt === "conflict") attempt = null
        } else if (!mayBeInFlight) reconcile(holder, defaults)
      }
      commit(holder, state.offer?.gate ?? false)
    },
    share(): AppearanceShare | null {
      if (!holds() || !holder || holder.id === null || known !== null || attempt === "pending" || attempt === "conflict") return null
      const home = homeOf(holder)
      const profile = readProfile(home)
      const choices = localChoices(holder, profile.choices)
      const sent = profile.sent ?? []
      const repeated = sent.some((earlier) => sameChoices(earlier, choices))
      if (!repeated) writeProfile(home, { ...profile, choices, sent: [...sent, choices] })
      attempt = "pending"
      commit(holder, state.offer?.gate ?? false)
      return { owner: state.owner, userId: holder.id, choices, repeated }
    },
    refused({ userId, choices, repeated }: AppearanceShare) {
      if (repeated) return
      const { sent = [], ...profile } = readProfile(profileKey(userId))
      const others = sent.filter((earlier) => !sameChoices(earlier, choices))
      writeProfile(profileKey(userId), others.length ? { ...profile, sent: others } : profile)
    },
    shared(share: AppearanceShare) {
      if (!answers(share) || !holder) return
      if (!known) learn(share.choices)
      conclude(holder, share.choices)
      attempt = "saved"
      commit(holder, state.offer?.gate ?? false)
    },
    notShared(share: AppearanceShare, taken: boolean) {
      if (!answers(share) || !holder || attempt !== "pending") return
      attempt = taken ? "conflict" : "failed"
      if (known) reconcile(holder, known)
      commit(holder, state.offer?.gate ?? false)
    },
    choose(change: AppearanceChoices): AppearanceEdit | null {
      if (!holds() || !holder) return null
      const home = homeOf(holder)
      const profile = readProfile(home)
      const follows = (setting: AppearanceSetting) => editing() && choiceFor(profile.choices, setting) === undefined
      writeProfile(home, { ...profile, choices: mergedChoices(profile.choices, filteredChoices(change, (setting) => !follows(setting))) })
      const seen = shown(state.choices)
      const edits = filteredChoices(change, (setting, value) => follows(setting) && choiceFor(seen, setting) !== value)
      if (!isFollowing(edits)) {
        attempt = null
        unsaved = nothing
        queued = mergedChoices(queued, edits)
      }
      const next = nextEdit(holder)
      commit(holder, state.offer?.gate ?? false)
      return next
    },
    edited(edit: AppearanceEdit, answer: AppearanceChoices | null): { readonly kept: boolean; readonly next: AppearanceEdit | null } | null {
      if (!answers(edit) || !holder || edit !== sending) return null
      sending = null
      const asked = editing() ? edit.choices : mergedChoices(edit.choices, queued)
      if (!editing()) queued = nothing
      const newer = mergedChoices(queued, readProfile(homeOf(holder)).choices)
      const missing = filteredChoices(remainingChoices(asked, answer ?? known ?? nothing), (setting) => choiceFor(newer, setting) === undefined)
      const kept = isFollowing(missing)
      const latest = known ?? answer
      if (kept && latest) keepCopy(edit.userId, latest)
      else if (known === null) keepHere(holder, missing)
      else unsaved = mergedChoices(unsaved, missing)
      const next = nextEdit(holder)
      commit(holder, state.offer?.gate ?? false)
      return { kept, next }
    },
    scope(setting: AppearanceSetting, scope: AppearanceScope) {
      if (!holds() || !holder || !editing()) return
      const home = homeOf(holder)
      const profile = readProfile(home)
      const own = choiceFor(profile.choices, setting)
      const value = own ?? choiceFor(state.choices, setting) ?? choiceFor(shown(state.choices), setting)
      if (value === undefined || (own === undefined) === (scope === "shared")) return
      const change = choiceOf(setting, value)
      writeProfile(home, { ...profile, choices: scope === "device" ? mergedChoices(profile.choices, change) : remainingChoices(profile.choices, change) })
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
