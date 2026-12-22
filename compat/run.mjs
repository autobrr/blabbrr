import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { once } from "node:events"
import { appendFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync } from "node:fs"
import { createServer } from "node:net"
import { homedir, tmpdir } from "node:os"
import { join, resolve } from "node:path"
import { createInterface } from "node:readline"
import { setTimeout as sleep } from "node:timers/promises"
import { pathToFileURL } from "node:url"

import { answerChanges, contractChanges, requireTags, supportedReleases } from "./rules.mjs"

const root = resolve(import.meta.dirname, "..")
const cache = join(process.env.XDG_CACHE_HOME || join(homedir(), ".cache"), "blabbrr", "compat")
const clean = Object.fromEntries(Object.entries(process.env).filter(([name]) => !name.startsWith("BLABBRR__")))
const readJSON = (...path) => JSON.parse(readFileSync(join(...path), "utf8"))

function output(program, args, cwd = root) {
  return execFileSync(program, args, { cwd, env: clean, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"] }).trim()
}

async function run(program, args, { cwd = root, env } = {}) {
  const child = spawn(program, args, { cwd, env: { ...clean, ...env }, stdio: ["ignore", "inherit", "inherit"] })
  const [status, signal] = await once(child, "close")
  assert.equal(status, 0, [program, ...args].join(" ") + " failed (" + (signal ?? status) + ")")
}

function supported() {
  const format = "%(refname:short) %(creatordate:unix) %(if)%(*objectname)%(then)%(*objectname)%(else)%(objectname)%(end)"
  const tags = output("git", ["for-each-ref", "--format=" + format, "refs/tags"]).split("\n").filter(Boolean).map((line) => {
    const [name, date, commit] = line.split(" ")
    return { name, commit, date: new Date(Number(date) * 1000) }
  })
  return { tags, ...supportedReleases(tags, readJSON(root, "internal/compat/compat.json"), new Date()) }
}

const releaseDirectory = ({ name, commit }) => join(cache, name + "-" + commit + "-" + process.platform + "-" + process.arch)
const distinct = ({ clients, servers }) => [...new Set([...clients, ...servers])]

const versionOf = (directory) => output(join(directory, "blabbrr"), ["--version"]).replace("blabbrr version ", "")

async function buildServer(directory, version) {
  await run("go", ["build", "-ldflags", "-X main.version=" + version, "-o", join(directory, "blabbrr"), "./cmd/blabbrr"])
  assert.equal(versionOf(directory), version)
  await run("go", ["test", "-count=1", "-run", "^TestContract", "./internal/api", "./internal/push"], { env: { BLABBRR__CONTRACT: directory } })
}

async function buildScript(directory, version) {
  const cwd = join(root, "web")
  await run("pnpm", ["install", "--frozen-lockfile", "--reporter=silent"], { cwd })
  await run("pnpm", ["exec", "vite", "build", "--config", "../compat/vite.config.mjs"], { cwd, env: { BLABBRR__VERSION: version, BLABBRR__COMPAT_OUT: directory } })
}

async function build(directory) {
  mkdirSync(directory, { recursive: true })
  const version = output("sh", [".github/version.sh"])
  const results = await Promise.allSettled([buildServer(directory, version), buildScript(directory, version)])
  for (const { status, reason } of results) if (status === "rejected") throw reason
  for (const file of ["routes.json", "push.json", "script.mjs"]) assert(existsSync(join(directory, file)), "The build left out " + file)
}

async function buildReleases(releases) {
  mkdirSync(cache, { recursive: true })
  for (const release of releases) {
    const directory = releaseDirectory(release)
    if (existsSync(directory)) continue
    console.log("Building " + release.name)
    const work = mkdtempSync(join(cache, "build-"))
    try {
      const checkout = join(work, "source")
      await run("git", ["clone", "--quiet", "--shared", "--no-tags", "--no-checkout", root, checkout])
      await run("git", ["-c", "advice.detachedHead=false", "checkout", "--quiet", release.commit], { cwd: checkout })
      await run("git", ["update-ref", "refs/tags/" + release.name, "HEAD"], { cwd: checkout })
      await run("node", ["compat/run.mjs", "build", join(work, "built")], { cwd: checkout })
      assert.equal(versionOf(join(work, "built")), release.name.slice(1), "The build of " + release.name + " carries another version")
      renameSync(join(work, "built"), directory)
    } finally {
      rmSync(work, { recursive: true, force: true })
    }
  }
}

async function freePort() {
  const server = createServer().listen(0, "127.0.0.1")
  await once(server, "listening")
  const { port } = server.address()
  server.close()
  await once(server, "close")
  return port
}

async function stop(child) {
  if (child.exitCode !== null || child.signalCode !== null) return
  const closed = once(child, "close")
  child.kill("SIGTERM")
  const force = setTimeout(() => { child.kill("SIGKILL") }, 10_000)
  await closed
  clearTimeout(force)
}

async function playAgainst(simulator, server, client) {
  const data = mkdtempSync(join(tmpdir(), "blabbrr-compat-"))
  const running = []
  let log = ""
  const start = (program, args) => {
    const child = spawn(program, args, { env: clean, stdio: ["ignore", "pipe", "pipe"] })
    child.stderr.on("data", (text) => { log += text })
    running.push(child)
    return child
  }
  try {
    const sim = start(simulator, [])
    const [irc] = await once(createInterface({ input: sim.stdout }), "line", { signal: AbortSignal.timeout(10_000) })
    const port = await freePort()
    const origin = "http://127.0.0.1:" + port
    const child = start(join(server, "blabbrr"), ["serve", "--listen", "127.0.0.1:" + port, "--data-dir", data])
    const deadline = Date.now() + 30_000
    while (!await fetch(origin + "/api/auth/check-setup", { signal: AbortSignal.timeout(Math.max(1, deadline - Date.now())) }).then((answer) => answer.ok, () => false)) {
      assert(child.exitCode === null && Date.now() < deadline, "The server did not start")
      await sleep(50)
    }
    const { play } = await import(pathToFileURL(join(client, "script.mjs")).href)
    return await play({ root: origin, irc, version: versionOf(server) })
  } catch (error) {
    console.error(log)
    throw error
  } finally {
    for (const child of running.reverse()) await stop(child)
    rmSync(data, { recursive: true, force: true })
  }
}

async function compare() {
  const releases = supported()
  const work = mkdtempSync(join(tmpdir(), "blabbrr-compat-"))
  const problems = []
  const check = async (name, find) => {
    const started = Date.now()
    const found = await find().catch((error) => [error.message])
    console.log((found.length ? "FAILED " : "passed ") + name + " (" + ((Date.now() - started) / 1000).toFixed(1) + " s)")
    if (found.length) problems.push([name, ...found].join("\n  "))
    return !found.length
  }
  try {
    await buildReleases(distinct(releases))
    console.log("Building this commit")
    const current = join(work, "current")
    await build(current)
    const simulator = join(work, "simnet")
    await run("go", ["build", "-o", simulator, "./cmd/simnet"])
    const contract = (directory) => ({ routes: readJSON(directory, "routes.json"), push: readJSON(directory, "push.json") })

    const sound = await check("This client with this server", async () => { await playAgainst(simulator, current, current); return [] })
    for (const release of releases.clients) {
      const released = releaseDirectory(release)
      await check("The routes and push alerts of " + release.name, async () => contractChanges(contract(released), contract(current)))
      await check("The client of " + release.name + " with this server", async () => {
        const before = await playAgainst(simulator, released, released)
        return answerChanges(before, await playAgainst(simulator, current, released))
      })
    }
    for (const release of sound ? releases.servers : []) {
      await check("This client with the server of " + release.name, async () => { await playAgainst(simulator, releaseDirectory(release), current); return [] })
    }
    if (!distinct(releases).length) console.log("There is no stable release yet, so there is nothing to compare.")
  } finally {
    rmSync(work, { recursive: true, force: true })
  }
  if (problems.length) {
    console.error("\nInstalled clients and servers update separately. Fix the code and leave these tests and the minimum versions alone.\n\n" + problems.join("\n"))
    process.exitCode = 1
  }
}

function list() {
  const { tags, ...sides } = supported()
  requireTags(tags, output("git", ["ls-remote", "--tags", "origin"]).split("\n").filter(Boolean).map((line) => {
    const [commit, ref] = line.split("\t")
    return { name: ref.slice("refs/tags/".length), commit }
  }))
  const releases = distinct(sides)
  console.log(releases.length ? "Comparing with " + releases.map((tag) => tag.name).join(" and ") : "There is no stable release yet, so there is nothing to compare.")
  if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, "builds=" + releases.map((tag) => tag.name + "-" + tag.commit).join("-") + "\n")
}

const [command, directory] = process.argv.slice(2)
if (command === "build" && directory) await build(resolve(directory))
else if (command === "releases") list()
else if (command === "prepare") await buildReleases(distinct(supported()))
else if (command === undefined) await compare()
else throw new Error("Usage: node compat/run.mjs [releases | prepare | build <directory>]")
