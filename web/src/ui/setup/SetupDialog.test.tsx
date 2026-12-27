import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act } from "react"
import { createRoot, type Root } from "react-dom/client"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { preset, type NetworkStatus, type SojuJob, type SojuMove, type SojuOffer } from "@/protocol"
import type * as Kit from "../kit"
import { SetupDialog } from "./SetupDialog"

const services = vi.hoisted(() => {
  const answer = { resolve: (_value: unknown): void => undefined, reject: (_reason: Error): void => undefined }
  const later = () => new Promise<never>((resolve, reject) => {
    answer.resolve = resolve as (value: unknown) => void
    answer.reject = reject
  })
  const offers: { list: unknown[]; custom?: unknown } = { list: [] }
  const state = {
    networks: [] as unknown[], sojuJobs: new Map<number, unknown>(), sojuMoves: new Map<number, unknown>(), sojuAttempts: new Map(),
    support: { "soju-history": true, "soju-move": true, "soju-setup": true },
  }
  const session = {
    getState: () => state, submitForm: (pending: Promise<unknown>) => pending, watchSoju: () => undefined,
    bringOldMessages: vi.fn(() => Promise.resolve()), importSoju: later, startMove: later, moveFromSoju: later,
  }
  const lookups = {
    presets: () => Promise.resolve({ presets: [], custom: offers.custom }),
    previewSoju: vi.fn(() => Promise.resolve(offers.list)), planMove: () => Promise.resolve(offers.list[0]),
  }
  return { answer, offers, state, session, lookups }
})

vi.mock("../kit", async (original) => ({
  ...await original<typeof Kit>(),
  useSession: () => services.session,
  useLookups: () => services.lookups,
  useSessionState: (select: (value: typeof services.state) => unknown) => select(services.state),
}))

const offer = (change: Partial<SojuOffer>): SojuOffer => ({
  soju: "1", state: "connected", network: 0, name: "Harbor", address: "irc.harbor.test:6697", tls: true, nick: "silt", username: "", realname: "",
  login: "password", account: "silt", paused: false, history: "available", complete: true, templates: [], channels: [], ...change,
})
const harbor: NetworkStatus = { id: 5, name: "Harbor", phase: "ready", muted: false, nick: "silt", revision: 1 }
const failed: SojuMove = { network: 5, state: "failed", reason: "The IRC server refused the account name or password.", channels: [] }

let root: Root
let host: HTMLElement
const close = vi.fn()
const settled = (work: () => void) => act(async () => {
  work()
  await new Promise((done) => setTimeout(done))
})
const panel = () => document.querySelector<HTMLElement>('[data-panel="setup"]')
const press = (name: string) => settled(() => {
  const found = [...panel()?.querySelectorAll<HTMLElement>("button, [role=radio], [role=checkbox]") ?? []].find((el) => (el.getAttribute("aria-label") ?? el.textContent).startsWith(name))
  if (!found) throw new Error(`no ${name}`)
  found.click()
})
const input = (key: string) => {
  const found = panel()?.querySelector<HTMLInputElement>(`input[data-field="${key}"]`)
  if (!found) throw new Error(`no ${key}`)
  return found
}
const type = (key: string, value: string) => settled(() => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set?.call(input(key), value)
  input(key).dispatchEvent(new Event("input", { bubbles: true }))
})

beforeEach(async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  vi.stubGlobal("matchMedia", () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} })
  HTMLElement.prototype.scrollIntoView = () => undefined
  close.mockClear()
  services.offers.custom = preset.parse({ id: "custom", name: "Another network", network: "Any IRC server", address: "", tls: true })
  services.state.networks = []
  services.state.sojuJobs = new Map<number, SojuJob>()
  services.state.sojuMoves = new Map<number, SojuMove>()
  host = document.body.appendChild(document.createElement("div"))
  root = createRoot(host)
  await settled(() => root.render(<QueryClientProvider client={new QueryClient()}><SetupDialog open onClose={close} /></QueryClientProvider>))
  await vi.waitFor(async () => {
    await settled(() => undefined)
    expect(panel()?.textContent).toContain("Import from soju")
  })
})

afterEach(() => {
  act(() => root.unmount())
  host.remove()
  vi.unstubAllGlobals()
})

async function login() {
  await press("Import from soju")
  for (const [key, value] of [["address", "soju.test:6697"], ["username", "silt"], ["password", "correct horse"]] as const) await type(key, value)
  await press("Find networks")
}

it("names the first network with a problem, also when a later one needs a certificate login", async () => {
  services.offers.list = [offer({}), offer({ soju: "2", name: "Lantern", login: "certificate", account: "" })]
  await login()
  await press("Move to blabbrr")
  await press("Move 2 networks")
  expect(panel()?.querySelector(".form-error")?.textContent).toBe("Harbor: Enter the IRC password, or clear the IRC account.")
  expect(document.activeElement).toBe(input("soju-0-password"))
  await type("soju-0-password", "disposable")
  await press("Move 2 networks")
  expect(panel()?.querySelector(".form-error")?.textContent).toBe("Lantern: Enter an IRC account and password to move it, or keep using soju.")
  expect(document.activeElement).toBe(input("soju-1-account"))
})

it("marks the refused field and says why beside it until something changes", async () => {
  services.offers.list = [offer({ login: "none", account: "", channels: [{ name: "#den", state: "joined", detached: false, hidden: false, join: true, inviteOnly: true, key: "none", checked: true }] })]
  await login()
  await press("Move to blabbrr")
  const marked = () => [...panel()?.querySelectorAll<HTMLElement>("[aria-invalid=true]") ?? []].map((el) => el.dataset.field)
  const reason = () => document.getElementById(panel()?.querySelector("[aria-invalid=true]")?.getAttribute("aria-describedby")?.split(" ")[0] ?? "")?.textContent
  expect(marked()).toEqual([])
  await press("Move 1 network")
  expect(marked()).toEqual(["soju-0-without-#den"])
  expect(reason()).toBe("#den needs an invite command, or your OK to move without it.")
  await type("soju-0-invite-0", "Bot")
  expect(marked()).toEqual([])
  await press("Move 1 network")
  expect(marked()).toEqual(["soju-0-invite-0"])
  expect(reason()).toBe("An invite needs a bot nick followed by a message.")
  expect(document.activeElement).toBe(input("soju-0-invite-0"))
})

it("offers another login or Close when soju has no networks", async () => {
  services.offers.list = []
  await login()
  const actions = () => [...panel()?.querySelectorAll(".sheet-actions button") ?? []].map((el) => el.textContent)
  expect(actions()).toEqual(["Close", "Use another soju login"])
  await press("Use another soju login")
  expect(input("password").value).toBe("")
  await type("password", "correct horse")
  await press("Find networks")
  await settled(() => panel()?.querySelector<HTMLElement>(".sheet-actions button")?.click())
  expect(close).toHaveBeenCalledOnce()
})

it("keeps the move pending while the reader checks the connection details", async () => {
  services.offers.list = [offer({})]
  await login()
  await press("Move to blabbrr")
  await type("soju-0-password", "disposable")
  await press("Move 1 network")
  const details = panel()?.querySelector("details")
  if (!details) throw new Error("no connection details")
  await settled(() => { details.open = true })
  expect(details.open).toBe(true)
  expect(input("soju-0-password").disabled).toBe(true)
  await press("Use another soju login")
  expect(input("soju-0-password").value).toBe("disposable")
  await settled(() => { services.answer.reject(new Error("The server cannot be reached.")) })
  expect(input("soju-0-password").disabled).toBe(false)
  expect(panel()?.querySelector(".form-error")?.textContent).toBe("The server cannot be reached.")
})

it("keeps a retry that fails after Back away from the progress and from the next try", async () => {
  services.offers.list = [offer({ network: 5 })]
  services.state.networks = [harbor]
  services.state.sojuMoves = new Map([[5, failed]])
  await press("Import from soju")
  await press("Try again")
  await type("soju-0-password", "disposable")
  await press("Move 1 network")
  const first = services.answer.reject
  await press("Back")
  await settled(() => { first(new Error("The server cannot be reached.")) })
  expect(panel()?.querySelector(".soju-progress")).not.toBeNull()
  expect(panel()?.querySelector(".form-error")?.textContent).toBe("")

  await press("Try again")
  expect(input("soju-0-password").value).toBe("")
  await type("soju-0-password", "disposable")
  await press("Move 1 network")
  const second = services.answer.resolve
  await press("Back")
  await press("Try again")
  await settled(() => { second(undefined) })
  expect(input("soju-0-password").value).toBe("")
})

it("gets old messages again without retrying the move that failed too", async () => {
  services.state.networks = [harbor]
  services.state.sojuMoves = new Map([[5, failed]])
  services.state.sojuJobs = new Map([[5, { network: 5, state: "failed", reason: "This network is disconnected.", chats: 0, chatsFetched: 0, fetched: 0, added: 0, present: 0 }]])
  await press("Import from soju")
  const row = panel()?.querySelector(".soju-choice")
  expect(row?.textContent).toContain("The IRC server refused the account name or password.")
  expect(row?.textContent).toContain("This network is disconnected.")
  await press("Get old messages · Harbor")
  expect(services.session.bringOldMessages).toHaveBeenCalledExactlyOnceWith(5)
  expect(panel()?.querySelector(".soju-progress")).not.toBeNull()
  services.offers.list = [offer({ network: 5 })]
  await press("Retry move · Harbor")
  expect(input("soju-0-password").value).toBe("")
})

it("shows that the old messages arrived after the move that failed for them", async () => {
  services.state.networks = [harbor]
  services.state.sojuMoves = new Map([[5, { ...failed, reason: "The network did not move because its old messages did not all arrive. This network is disconnected." }]])
  services.state.sojuJobs = new Map([[5, { network: 5, state: "done", chats: 3, chatsFetched: 3, fetched: 1200, added: 1200, present: 0 }]])
  await press("Import from soju")
  const text = panel()?.querySelector(".soju-choice")?.textContent
  expect(text).toContain("The old messages arrived. Try the move again.")
  expect(text).toContain("Added 1,200 old messages")
  expect(text).not.toContain("did not all arrive")
  services.offers.list = [offer({ network: 5 })]
  await press("Try again")
  expect(input("soju-0-password").value).toBe("")
  expect(panel()?.textContent).toContain("blabbrr already has the old messages.")
  expect(panel()?.textContent).not.toContain("did not all arrive")
  expect(panel()?.querySelector("[data-failed]")).toBeNull()
})

it("forgets the soju password when the reader chooses another login", async () => {
  services.offers.list = [offer({})]
  await login()
  await press("Use another soju login")
  expect(input("password").value).toBe("")
  expect(input("address").value).toBe("soju.test:6697")
  expect(input("username").value).toBe("silt")

  await press("Back to the tracker list")
  services.state.networks = [harbor]
  services.state.sojuMoves = new Map([[5, failed]])
  await press("Import from soju")
  await press("Import more networks")
  expect(input("password").value).toBe("")
})

it("keeps a refused soju password for the same server only", async () => {
  services.lookups.previewSoju.mockRejectedValueOnce(new Error("soju did not accept that username and password"))
  await login()
  expect(panel()?.querySelector(".form-error")?.textContent).toContain("did not accept")
  await type("username", "slit")
  await settled(() => panel()?.querySelector<HTMLElement>("[role=checkbox]")?.click())
  expect(input("password").value).toBe("correct horse")
  await type("address", "other.test:6697")
  expect(input("password").value).toBe("")
  expect(input("username").value).toBe("slit")
  await type("password", "another horse")
  await type("address", "other.test:6698")
  expect(input("password").value).toBe("another horse")
})

it("keeps the form that was opened after Back when a slow import ends", async () => {
  services.offers.list = [offer({})]
  await login()
  await settled(() => panel()?.querySelector<HTMLElement>('[data-field="soju-history"]')?.click())
  await press("Import 1 network")
  await press("Back to the tracker list")
  await press("Another network")
  await type("address", "irc.reef.test:6697")
  await settled(() => { services.answer.resolve(1) })
  expect(close).not.toHaveBeenCalled()
  expect(input("address").value).toBe("irc.reef.test:6697")
})
