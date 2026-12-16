import assert from "node:assert/strict"
import test from "node:test"

import { browserJobs } from "./browser-jobs.mjs"

const env = { BLABBRR__DEMO_PORT: "17001", BLABBRR__SIM_PORT: "17002", BLABBRR__BROWSER_JOBS: "2" }

test("workers use distinct ports and only the original simulator gets deep history", async () => {
  const names = ["small", "chat", "another", "search", "last"]
  const deep = new Set(["chat", "search"])
  const visits = []
  const active = new Set()
  let peak = 0
  await browserJobs(names, deep, async (name, ports) => {
    visits.push(name)
    if (deep.has(name)) assert.equal(ports.BLABBRR__SIM_PORT, env.BLABBRR__SIM_PORT)
    for (const port of Object.values(ports)) {
      assert(!active.has(port))
      active.add(port)
    }
    peak = Math.max(peak, active.size)
    await new Promise(resolve => setImmediate(resolve))
    for (const port of Object.values(ports)) active.delete(port)
  }, env)
  assert.equal(peak, 4)
  assert.deepEqual(visits.sort(), names.toSorted())
})

test("a failed worker stops new jobs and waits for active simulators", async () => {
  const visits = []
  await assert.rejects(browserJobs(["bad", "busy", "queued"], new Set(), async name => {
    if (name === "bad") throw new Error("failed check")
    await new Promise(resolve => setImmediate(resolve))
    visits.push(name)
  }, env), /failed check/)
  assert.deepEqual(visits, ["busy"])
})

test("a serial run keeps the specified ports and invalid job counts fail before setup", async () => {
  const calls = []
  const run = async (_, ports) => calls.push(ports.BLABBRR__SIM_PORT)
  await browserJobs(["first", "second"], new Set(), run, { ...env, BLABBRR__BROWSER_JOBS: "1" })
  for (const jobs of ["0", "1.5", "5"]) {
    await assert.rejects(browserJobs(["bad"], new Set(), run, { ...env, BLABBRR__BROWSER_JOBS: jobs }), /BLABBRR__BROWSER_JOBS/)
  }
  assert.deepEqual(calls, ["17002", "17002"])
})
