import { execFile } from "node:child_process"
import { mkdirSync, unlinkSync, writeFileSync } from "node:fs"
import os from "node:os"
import path from "node:path"
import { fileURLToPath } from "node:url"
import { promisify } from "node:util"

import { runMockSuite as runBrowserMockSuite } from "./browser-harness.mjs"
import { generateRandomPng } from "./lib.mjs"
import { startMockServer } from "./mock-server.mjs"

const execFileAsync = promisify(execFile)
const __dirname = path.dirname(fileURLToPath(import.meta.url))
const scratchDir = path.join(os.homedir(), ".cache/agent-scratch/blabbrr-providers/quax")
mkdirSync(scratchDir, { recursive: true })

const targetDir = path.join(scratchDir, "target")
const samplePath = path.join(scratchDir, "offline-sample.png")
const png = generateRandomPng()
writeFileSync(samplePath, png.bytes)

const mock = await startMockServer()
try {
  const browserReport = await runBrowserMockSuite(mock)

  const { stdout: runeOutput } = await execFileAsync(
    "cargo",
    [
      "run",
      "--quiet",
      "--manifest-path",
      path.join(__dirname, "rune-harness", "Cargo.toml"),
      "--",
      "--mode",
      "mock",
      "--base-url",
      mock.baseUrl,
      "--file-path",
      samplePath,
    ],
    {
      env: { ...process.env, CARGO_TARGET_DIR: targetDir },
      encoding: "utf8",
    },
  )
  const runeReport = JSON.parse(runeOutput)

  console.log(
    JSON.stringify(
      {
        offline: true,
        samplePngBytes: png.size,
        samplePngChunks: png.chunks.map((c) => c.type),
        chromium: browserReport,
        rune: runeReport,
      },
      null,
      2,
    ),
  )
} finally {
  await mock.close()
  try {
    unlinkSync(samplePath)
  } catch {
    // ignore cleanup error
  }
}
