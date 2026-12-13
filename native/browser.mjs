import assert from "node:assert/strict"
import { globSync } from "node:fs"

import { run } from "./fixtures.mjs"

const paired = ["activity", "client-parity", "gate"]
const helpers = ["browser", "notices", "preview-cards", "push", "visitor"]
const external = ["real-server"]
const suites = [
  "account", "channel", "chat", "clicks", "colours", "docks", "folds", "interface", "marks", "members",
  "menus", "moderation", "networks", "nicks", "order", "panes", "phone", "picker", "pings", "previews",
  "pwa", "quotes", "relays", "runs", "scroll", "search", "settings", "sidebar", "smoke", "themes", "topics", "viewport",
]
const known = [...paired, ...helpers, ...external, ...suites].map(name => name + ".mjs")
const files = globSync("**/*.{mjs,js,cjs,ts,mts,cts}", { cwd: "web/e2e" })
assert.deepEqual(known.sort(), files.sort(), "Register every browser scenario in native/browser.mjs")

const variants = new Map([["scroll", "--phone"], ["themes", "--phone"]])
if (process.env.BLABBRR_TEST_WEBKIT === "1") variants.set("viewport", "--webkit")
const options = new Map([["account", "--account"], ["colours", "--quiet"], ["folds", "--quiet"], ["members", "--quiet"], ["menus", "--quiet"], ["quotes", "--quiet"], ["scroll", "--quiet"]])
const labels = new Map([["colours", "colour"], ["networks", "network"], ["themes", "theme"]])
const completed = new Set()

async function check(name, variant) {
  const id = [name, variant].filter(Boolean).join(" ")
  const demo = ["bash", "native/demo.sh"]
  if (options.has(name)) demo.push(options.get(name))
  const command = [...demo, "bash", "native/check.sh", "browser", name]
  if (variant) command.push(variant)
  const receipts = []
  console.log("Running " + id)
  await run(command, {}, line => {
    console.log(line)
    if (line.endsWith(" check passed")) receipts.push(line)
  })
  const label = [labels.get(name) ?? name, variant].filter(Boolean).join(" ")
  assert.deepEqual(receipts, [label + " check passed"], "Expected exactly one successful result for " + id)
  assert.ok(!completed.has(id), "Repeated browser scenario " + id)
  completed.add(id)
}

if (process.argv.includes("--macos-gestures")) {
  await check("panes")
  await check("viewport")
  await check("viewport", "--webkit")
  assert.deepEqual(completed, new Set(["panes", "viewport", "viewport --webkit"]))
} else {
  for (const name of suites) {
    await check(name)
    if (variants.has(name)) await check(name, variants.get(name))
  }
  assert.equal(completed.size, suites.length + variants.size, "Missing browser scenarios")
}
console.log("All " + completed.size + " local browser scenarios passed")
