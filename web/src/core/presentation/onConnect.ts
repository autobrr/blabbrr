import type { ConnectChange, NetworkSettings } from "@/protocol"

import { secretLabel, secretReference, secretReferences, validSecretName } from "./invite"
import type { CommandRow, Draft } from "./networkEditor"

type Settings = NonNullable<NetworkSettings["onConnect"]>
const operator = "oper_password"
const operRef = secretReference(operator)

export type ConnectDraft = {
  connectRevision?: string
  connectEnabled: boolean
  saveOperator: boolean
  confirmDestination: boolean
  commands: CommandRow[]
  connectSecrets: Record<string, string | null>
}

export function initialConnect(plan?: Settings): ConnectDraft {
  return {
    connectRevision: plan?.revision, connectEnabled: plan?.enabled ?? false, saveOperator: plan?.saveOperator ?? false,
    confirmDestination: false, connectSecrets: {}, commands: plan?.rows.map(({ id, template }, key) => ({ id, key, value: template ?? "" })) ?? [],
  }
}

function keys(draft: Draft) {
  return [...new Set(draft.commands.flatMap(({ value }) => /^\/msg /i.test(value) ? secretReferences(value) : []))]
    .filter((name) => name !== operator && validSecretName(name))
}

function hasOperator(draft: Draft) {
  return draft.commands.some(({ value }) => /^\/oper(?: |$)/i.test(value))
}

export function connectValue(draft: Draft, name: string) {
  return Object.hasOwn(draft.connectSecrets, name) ? draft.connectSecrets[name] : ""
}

export function connectResets(draft: Draft): Record<string, string> {
  const resets: Record<string, string> = {}
  if (draft.confirmDestination) {
    for (const key of ["address", "tls", "account", "nick", "serverPassword", "accountPassword"]) resets[key] = "confirmDestination"
  }
  if (draft.saveOperator) resets.saveOperator = "connect-" + operator
  return resets
}

export function connectChange(draft: Draft): ConnectChange | undefined {
  if (draft.connectRevision === undefined) return undefined
  const saveOperator = draft.saveOperator && hasOperator(draft)
  const secrets: Record<string, string> = {}
  for (const name of keys(draft)) {
    const value = connectValue(draft, name)
    if (value !== "") secrets[name] = value ?? ""
  }
  return {
    revision: draft.connectRevision, enabled: draft.connectEnabled, saveOperator, secrets,
    operatorPassword: saveOperator ? connectValue(draft, operator) || undefined : undefined,
    destination: draft.confirmDestination ? { address: draft.address.trim(), tls: draft.tls, account: draft.account.trim(), nick: draft.nick.trim() } : undefined,
    rows: draft.commands.map(({ id, value }) => ({ id, text: value || undefined })),
  }
}

export function connectChanged(plan: Settings | undefined, edit: ReturnType<typeof connectChange>) {
  if (!plan || !edit || (edit.enabled && !edit.rows.length) || (!plan.enabled && !edit.enabled)) return false
  return plan.enabled !== edit.enabled || edit.saveOperator !== plan.saveOperator || !!edit.operatorPassword ||
    Object.keys(edit.secrets).length > 0 || edit.rows.length !== plan.rows.length ||
    edit.rows.some(({ id, text }, i) => id !== plan.rows[i]?.id || text !== plan.rows[i]?.template)
}

function moved(settings: NetworkSettings, draft: Draft) {
  if (!settings.onConnect?.rows.length || !draft.commands.length) return false
  const nick = draft.nick.trim()
  const account = draft.account.trim()
  return settings.address !== draft.address.trim() || settings.tls !== draft.tls || settings.account !== account ||
    draft.serverPassword !== "" || (account.includes("/") && draft.accountPassword !== "") ||
    (settings.nick !== nick && (nick.includes("/") || settings.nick.includes("/")))
}

function check(key: "connectEnabled" | "saveOperator" | "confirmDestination", label: string, hint: string) {
  return { kind: "check", key, label, hint, attached: key === "saveOperator" } as const
}

export function connectFields(settings: NetworkSettings, draft: Draft) {
  const plan = settings.onConnect
  if (!plan) return []
  const enabled = check("connectEnabled", "Run commands on connect", "Run a list after sign-in on every new IRC connection, even when your clients are closed.")
  if (!draft.connectEnabled && !draft.commands.length) return [enabled]
  const rows = draft.commands.map(({ key, id }, index) => {
    const before = plan.rows.find((row) => row.id === id)
    const hidden = before && !before.template
    const move = (to: number, label: string) => {
      const order = draft.commands.map((item) => item.key)
      const other = order[to]
      if (other === undefined) return { label, order: null }
      order[index] = other
      order[to] = key
      return { label, order }
    }
    return {
      key, options: `Command ${index + 1} options`, label: `On-connect command ${index + 1}`, remove: `Remove command ${index + 1}`,
      up: move(index - 1, `Move command ${index + 1} up`), down: move(index + 1, `Move command ${index + 1} down`), masked: !!hidden,
      placeholder: hidden ? before.state === "saved" ? "Saved. Type to replace." : "Unreadable. Retype it." : "/mode +R",
    }
  })
  const commands = {
    kind: "commands", key: "commands", label: "Commands", add: "Add a command", rows,
    hint: !rows.length ? "Add /mode, /msg, /oper or /sajoin."
      : "Enter one command per row. Use ${secret:key} for a bot key.",
  } as const
  const secret = (name: string, state: Settings["operator"]) => {
    const disabled = name === operator ? state !== "none" && !draft.saveOperator : connectValue(draft, name) === null
    const label = name === operator ? "IRC operator password" : secretLabel(name).replace(/^./, (c) => c.toUpperCase()).replaceAll("_", " ")
    return {
      kind: "secret", key: "connect-" + name, label, disabled,
      placeholder: disabled ? "Removed when you save" : state === "unreadable" ? "Unreadable. Retype it." : state === "saved" ? "Saved. Type to replace." : "",
      consent: name === operator ? "saveOperator" : undefined,
      toggle: state === "none" ? null : `${disabled ? "Keep" : "Remove"} saved ${label}`,
      hint: `Fills ${secretReference(name)} on this network.`,
    } as const
  }
  const fields: (typeof enabled | typeof commands | ReturnType<typeof secret>)[] = [enabled, commands]
  for (const name of keys(draft)) fields.push(secret(name, Object.hasOwn(plan.secrets, name) ? plan.secrets[name] ?? "none" : "none"))
  if (hasOperator(draft)) {
    fields.push(secret(operator, plan.operator))
    fields.push(check("saveOperator", "Save and reuse IRC operator password", "blabbrr encrypts it. Uncheck to delete it."))
  }
  if (moved(settings, draft)) fields.push(check("confirmDestination", "Keep commands and secrets on the new connection", "Check the server, TLS and sign-in settings. A bouncer login can select another IRC network."))
  return fields
}

function fits(line: string) {
  let bytes = 0
  for (const c of line) {
    const n = c.codePointAt(0) ?? 0
    bytes += n < 128 ? 1 : n < 2048 ? 2 : n < 65536 ? 3 : 4
    if (bytes > 510) return false
  }
  return true
}

function nick(value: string) {
  return !!value && !/^[#&!+]|[,\s:$*?!@/]/.test(value)
}

function wire(command: string, target: string, body: string) {
  return command + " " + target + " " + (/^:| /.test(body) ? ":" : "") + body
}

export function invalidConnect(settings: NetworkSettings, draft: Draft) {
  const plan = settings.onConnect
  if (!plan) return null
  if (draft.commands.length > 32 || (draft.connectEnabled && !draft.commands.length)) {
    return { field: "add-command", reason: "Enter 1 to 32 commands to run on connect." }
  }
  let oper = false
  for (const [index, row] of draft.commands.entries()) {
    const problem = (reason: string, field = `command-${row.key}`) => ({ field, reason: `On connect step ${index + 1}. ${reason}` })
    const text = row.value
    if (!text && row.id) {
      const before = plan.rows.find(({ id }) => id === row.id)
      if (before && !before.template && (!draft.connectEnabled || before.state === "saved")) continue
    }
    const [verb = "", target = "", ...parts] = text.split(" ")
    const body = parts.join(" ")
    let line = text
    if (/[\r\n\0]/.test(text) || !fits(text)) return problem("Keep each command on one IRC line.")
    switch (verb.toLowerCase()) {
      case "/mode":
        if (parts.length || !/^([+-][A-Za-z]+)+$/.test(target)) return problem("Set a mode on your current nick, like /mode +R.")
        line = wire("MODE", draft.nick.trim(), target)
        break
      case "/msg": {
        if (!nick(target) || !body.trim()) return problem("Enter a bot nick and a message.")
        if (/\$\{secret:[^}]*$/.test(body)) return problem("Close the key reference with a }.")
        for (const name of secretReferences(body)) {
          if (!validSecretName(name) || name === operator) return problem("Use a bot key like ${secret:key}. Only /oper can use the operator password.")
          const value = connectValue(draft, name)
          if (draft.connectEnabled && !value && (value === null || plan.secrets[name] !== "saved")) return problem("Enter the missing bot key.", "connect-" + name)
        }
        line = wire("PRIVMSG", target, body.replace(/\$\{secret:([^}]*)\}/g, (_, name: string) => connectValue(draft, name) || ""))
        break
      }
      case "/oper": {
        if (oper || !nick(target) || body !== operRef) return problem(`Use /oper once with your operator name and ${operRef}.`)
        oper = true
        if (draft.connectEnabled && !draft.saveOperator) return problem("Allow blabbrr to save and reuse the IRC operator password.", "saveOperator")
        const value = connectValue(draft, operator)
        if (draft.saveOperator && !value && (plan.operator === "none" || (draft.connectEnabled && plan.operator === "unreadable"))) return problem("Enter the IRC operator password.", "connect-" + operator)
        line = wire("OPER", target, value ?? "")
        break
      }
      case "/sajoin":
        if (!oper) return problem("Put /oper before /sajoin. OperServ messages do not grant IRC operator status.")
        if ((parts.length && !nick(target)) || text.includes("\x07") || !/^[#&!+][^,\s:$]+$/.test(parts.length ? body : target)) return problem("Use /sajoin #channel or /sajoin nick #channel.")
        break
      default: return problem("Use /mode, /msg, /oper or /sajoin.")
    }
    if (!fits(line) || /[\r\n\0]/.test(line)) return problem("The command and its keys must fit on one IRC line.")
  }
  if (moved(settings, draft) && !draft.confirmDestination) return { field: "confirmDestination", reason: "Confirm the server and sign-in settings for On connect." }
  return null
}
