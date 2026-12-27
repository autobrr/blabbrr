import assert from "node:assert/strict"
import { globSync } from "node:fs"

import { browserJobs } from "./browser-jobs.mjs"
import { run } from "./fixtures.mjs"
import { withProvider } from "./oidc.mjs"

const paired = ["activity", "autobrr", "client-parity", "conversations", "destinations", "direct", "emoji", "gate", "gofile", "storage", "s3", "upload-default", "zipline"]
const helpers = ["appearance-offer", "appearance-sharing", "browser", "chat-fonts", "dragged-rooms", "notices", "passwords", "preview-cards", "push", "upload-host", "visitor"]
const external = ["real-server"]
// Chat also measures the time from Enter to the first painted message.
const timing = ["panes", "scroll", "viewport", "chat"]
const remaining = [
  "account", "channel", "clicks", "colours", "docks", "folds", "images", "interface", "marks", "members",
  "menus", "moderation", "networks", "nicks", "oidc", "order", "phone", "picker", "pings", "previews",
  "pwa", "quotes", "relays", "runs", "search", "settings", "sidebar", "smoke", "themes", "topics", "updates",
]
const suites = [...timing, ...remaining]
const known = [...paired, ...helpers, ...external, ...suites].map(name => name + ".mjs")
const files = globSync("**/*.{mjs,js,cjs,ts,mts,cts}", { cwd: "web/e2e" })
assert.deepEqual(known.sort(), files.sort(), "Register every browser scenario in native/browser.mjs")

const variants = new Map([["oidc", "--auto"], ["scroll", "--phone"], ["themes", "--phone"]])
if (process.env.BLABBRR__TEST_WEBKIT === "1") variants.set("viewport", "--webkit")
const options = new Map([["account", "--account"], ["colours", "--quiet"], ["folds", "--still"], ["members", "--quiet"], ["menus", "--quiet"], ["phone", "--still"], ["quotes", "--quiet"], ["runs", "--still"], ["scroll", "--quiet"], ["topics", "--still"]])
const labels = new Map([["colours", "colour"], ["networks", "network"], ["themes", "theme"]])
const completed = new Set()

const large = new Set(["panes", "scroll", "viewport", "chat", "search"])

async function check(name, variant, env = {}) {
  const id = [name, variant].filter(Boolean).join(" ")
  const demo = ["bash", "native/demo.sh"]
  if (variant === "--auto") demo.push("--base")
  if (options.has(name)) demo.push(options.get(name))
  if (name !== "account") demo.push(large.has(name) ? "--long-chat" : "--small")
  if (name === "images") env = { ...env, BLABBRR__UPLOAD_LIMIT: "1" }
  if (name === "phone") env = { ...env, BLABBRR__EXTERNAL_UPLOADS_ENABLED: "true" }
  const command = [...demo, "bash", "native/check.sh", "browser", name]
  if (variant) command.push(variant)
  const receipts = []
  console.log("Running " + id)
  await run(command, { ...env, BLABBRR__UPLOADS_ENABLED: String(name === "chat" || name === "pwa" || name === "images" || name === "phone") }, line => {
    console.log(line)
    if (line.endsWith(" check passed")) receipts.push(line)
  })
  const label = [labels.get(name) ?? name, variant].filter(Boolean).join(" ")
  assert.deepEqual(receipts, [label + " check passed"], "Expected exactly one successful result for " + id)
  assert.ok(!completed.has(id), "Repeated browser scenario " + id)
  completed.add(id)
}

async function scenario(name, env) {
  if (name === "oidc") {
    const port = env?.BLABBRR__DEMO_PORT ?? process.env.BLABBRR__DEMO_PORT ?? 7495
    for (const variant of [undefined, variants.get(name)]) {
      const base = variant ? "/irc/blabbrr/" : "/"
      await withProvider(`http://127.0.0.1:${port}${base}api/auth/oidc/callback`, config =>
        check(name, variant, { ...env, ...config, BLABBRR__OIDC_AUTO_REDIRECT: String(!!variant) }))
    }
    return
  }
  if (variants.has(name)) await check(name, variants.get(name), env)
  await check(name, undefined, env)
}

const [mode, ...extra] = process.argv.slice(2)
if (mode === "--only") {
  assert(extra.length === 1 && suites.includes(extra[0]), "Choose a browser scenario: " + suites.join(", "))
  await scenario(extra[0])
} else if (mode === "--macos-gestures") {
  assert.deepEqual(extra, [])
  await check("panes")
  await check("viewport")
  await check("viewport", "--webkit")
  assert.deepEqual(completed, new Set(["panes", "viewport", "viewport --webkit"]))
} else {
  assert.deepEqual(extra, [])
  assert.ok(mode === undefined || mode === "--timing" || mode === "--remaining", "Unknown browser suite: " + mode)
  const selected = mode === "--timing" ? timing : mode === "--remaining" ? remaining : suites
  if (mode !== "--remaining") {
    for (const name of timing) await scenario(name)
  }
  if (mode !== "--timing") await browserJobs(remaining, large, scenario)
  const expected = new Set(selected)
  for (const [name, flag] of variants) {
    assert.ok(suites.includes(name), "Unknown browser variant: " + name)
    if (selected.includes(name)) expected.add(name + " " + flag)
  }
  assert.deepEqual(completed, expected, "Missing browser scenarios")
}
console.log("All " + completed.size + " local browser scenarios passed")
