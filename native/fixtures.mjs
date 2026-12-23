import assert from "node:assert/strict"
import { spawn } from "node:child_process"
import { once } from "node:events"
import { join } from "node:path"
import { createInterface } from "node:readline"

export async function run([program, ...args], env, read) {
  const child = spawn(program, args, { stdio: ["inherit", "pipe", "inherit"], env: { ...process.env, ...env } })
  const lines = createInterface({ input: child.stdout })
  lines.on("line", read)
  const [status, signal] = await once(child, "close")
  assert.equal(status, 0, program + " " + args.join(" ") + " failed (" + (signal ?? status) + ")")
}

const passed = new Set()
const desktopOnly = process.env.BLABBRR__DESKTOP_ONLY === "1"
const binaries = new Map()

function testBinary(crate) {
  if (!binaries.has(crate)) binaries.set(crate, buildBinary(crate))
  return binaries.get(crate)
}

async function buildBinary(crate) {
  const command = ["cargo", "test", "--locked", "--manifest-path", "native/Cargo.toml", "-p", crate, "--no-run", "--message-format=json-render-diagnostics"]
  const paths = []
  await run(command, {}, (line) => {
    const artifact = JSON.parse(line)
    if (artifact.reason === "compiler-artifact" && artifact.profile.test && artifact.executable) paths.push(artifact.executable)
  })
  assert.equal(paths.length, 1, "Expected one test binary for " + crate)
  let [binary] = paths
  if (process.platform === "darwin" && crate === "blabbrr-desktop") {
    await run(["bash", "native/macos.sh", "--package", binary], { BLABBRR__SIGN_IDENTITY: "", BLABBRR__VERSION: "" }, (app) => {
      binary = join(app, "Contents/MacOS/blabbrr")
    })
  }
  return binary
}

export async function checkNative(crate, test, env, demo) {
  if (desktopOnly && crate === "blabbrr-core") return
  const command = [await testBinary(crate), test, "--exact", "--ignored", "--format", "pretty", "--color", "never"]
  const flags = { autobrr: ["--still", "--small"], emoji: ["--still", "--small"], gofile: ["--still", "--small"], s3: ["--still", "--small"], "upload-default": ["--still", "--small"], zipline: ["--still", "--small"], destinations: ["--still", "--small"], oidc: ["--small"], startup: ["--small"], gate: ["--fresh"], conversations: ["--small"], storage: ["--still", "--small"], direct: ["--still", "--small"], chat: ["--long-chat"] }
  const setup = demo ? ["bash", "native/demo.sh", ...(flags[demo] ?? []), "bash", "native/check.sh", demo] : []
  let matches = 0
  await run([...setup, ...command], { ...env, BLABBRR__UPLOADS_ENABLED: String(demo === "chat" || demo === "upload-default") }, (line) => {
    console.log(line)
    if (line === "test " + test + " ... ok") matches++
  })
  assert.equal(matches, 1, "Expected exactly one passing Rust fixture for " + crate + " " + test + ". Check the test name and #[ignore].")
  const id = crate + " " + test
  assert.ok(!passed.has(id), "Repeated fixture " + id + ". Give each scenario a separate Rust test.")
  passed.add(id)
}

export async function verifyFixtures() {
  const expected = new Set()
  for (const crate of ["blabbrr-core", "blabbrr-desktop"]) {
    if (desktopOnly && crate === "blabbrr-core") continue
    await run([await testBinary(crate), "--ignored", "--list", "--color", "never"], {}, (line) => {
      if (line.endsWith(": test")) expected.add(crate + " " + line.slice(0, -6))
    })
  }
  assert.ok(expected.size > 0, "Cargo did not list any ignored fixtures")
  assert.deepEqual(passed, expected, "Every ignored Rust test needs a fixture in the parity suite")
  console.log("All " + expected.size + " Rust fixture tests passed")
}
