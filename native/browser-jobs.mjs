import assert from "node:assert/strict"
import { availableParallelism } from "node:os"

export function workerCount(env = process.env) {
  const count = Number(env.BLABBRR__BROWSER_JOBS ?? (availableParallelism() >= 4 ? 2 : 1))
  assert(Number.isInteger(count) && count >= 1 && count <= 4, "BLABBRR__BROWSER_JOBS must be 1 to 4")
  return count
}

export async function browserJobs(names, large, run, env = process.env) {
  const count = workerCount(env)
  const demo = Number(env.BLABBRR__DEMO_PORT ?? 7495)
  const sim = Number(env.BLABBRR__SIM_PORT ?? 16710)
  const stride = Math.abs(demo - sim) < count ? count : 1
  assert(demo !== sim && Math.max(demo, sim) + (count - 1) * stride <= 65535, "Browser workers need separate demo and simulator port ranges")

  // The saved network uses the first worker's simulator address.
  const deep = names.filter(name => large.has(name))
  const queue = names.filter(name => !large.has(name))
  let failure
  async function worker(index) {
    const ports = { BLABBRR__DEMO_PORT: String(demo + index * stride), BLABBRR__SIM_PORT: String(sim + index * stride) }
    while (!failure) {
      const next = (index === 0 && deep.length ? deep : queue).shift()
      if (!next) return
      try {
        await run(next, ports)
      } catch (error) {
        failure ??= error
      }
    }
  }
  await Promise.all(Array.from({ length: count }, (_, i) => worker(i)))
  if (failure) throw failure
}
