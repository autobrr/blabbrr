import assert from "node:assert/strict"
import { spawn } from "node:child_process"
import { once } from "node:events"
import { createInterface } from "node:readline"

function cargo(crate, ...args) {
  const runner = crate === "blabbrr-desktop" ? ["--config", "native/runner.toml"] : []
  return ["cargo", "test", ...runner, "--locked", "--manifest-path", "native/Cargo.toml", "-p", crate, ...args]
}

export async function run([program, ...args], env, read) {
  const child = spawn(program, args, { stdio: ["inherit", "pipe", "inherit"], env: { ...process.env, ...env } })
  const lines = createInterface({ input: child.stdout })
  lines.on("line", read)
  const [status, signal] = await once(child, "close")
  assert.equal(status, 0, program + " " + args.join(" ") + " failed (" + (signal ?? status) + ")")
}

const passed = new Set()

export async function checkNative(crate, test, env, demo) {
  const command = cargo(crate, test, "--", "--exact", "--ignored", "--format", "pretty", "--color", "never")
  const setup = demo ? ["bash", "native/demo.sh", ...(demo === "gate" ? ["--fresh"] : []), "bash", "native/check.sh", demo] : []
  let matches = 0
  await run([...setup, ...command], env, (line) => {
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
    await run(cargo(crate, "--", "--ignored", "--list", "--color", "never"), {}, (line) => {
      if (line.endsWith(": test")) expected.add(crate + " " + line.slice(0, -6))
    })
  }
  assert.ok(expected.size > 0, "Cargo did not list any ignored fixtures")
  assert.deepEqual(passed, expected, "Every ignored Rust test needs a fixture in the parity suite")
  console.log("All " + expected.size + " Rust fixture tests passed")
}
