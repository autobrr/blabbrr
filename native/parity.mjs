import { workerCount } from "./browser-jobs.mjs"
import { checkNative, verifyFixtures } from "./fixtures.mjs"

async function simulator() {
  await checkNative("blabbrr-desktop", "tests::account_with_the_demo", {}, "gate")
  await checkNative("blabbrr-core", "tests::startup_only_reads_the_session", {}, "startup")
  await checkNative("blabbrr-desktop", "tests::conversations::everyday_chat", {}, "conversations")
  await checkNative("blabbrr-desktop", "tests::direct::switch_from_soju", {}, "direct")
  await checkNative("blabbrr-desktop", "tests::storage::history_settings", { BLABBRR__STORAGE_BUDGET: "1" }, "storage")
  await checkNative("blabbrr-desktop", "tests::chat_with_the_demo", {}, "chat")
}

// Activity serves its own fixtures on an ephemeral port. Each suite changes
// state between steps, so keep the tests inside each suite in order.
const activity = import("../web/e2e/activity.mjs")
if (workerCount() === 1) {
  await activity
  await simulator()
} else {
  const results = await Promise.allSettled([activity, simulator()])
  for (const result of results) {
    if (result.status === "rejected") throw result.reason
  }
}
await verifyFixtures()
