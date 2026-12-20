import { withProvider } from "./oidc.mjs"
import { workerCount } from "./browser-jobs.mjs"
import { checkNative, verifyFixtures } from "./fixtures.mjs"

async function simulator() {
  const port = process.env.BLABBRR__DEMO_PORT ?? 7495
  await withProvider(`http://127.0.0.1:${port}/api/auth/oidc/callback`, config =>
    checkNative("blabbrr-desktop", "tests::provider::browser_sign_in", { ...config, BLABBRR__OIDC_AUTO_REDIRECT: "true" }, "oidc"))

  await checkNative("blabbrr-desktop", "tests::account_with_the_demo", {}, "gate")
  await checkNative("blabbrr-core", "tests::startup_only_reads_the_session", {}, "startup")
  await checkNative("blabbrr-desktop", "tests::conversations::everyday_chat", {}, "conversations")
  await checkNative("blabbrr-desktop", "tests::emoji::composer_emoji", {}, "emoji")
  await checkNative("blabbrr-desktop", "tests::autobrr::confirm_revocation", {}, "autobrr")
  await checkNative("blabbrr-desktop", "tests::direct::switch_from_soju", {}, "direct")
  await checkNative("blabbrr-desktop", "tests::transfers::external_uploads", { BLABBRR__EXTERNAL_UPLOADS_ENABLED: "true" }, "destinations")
  await checkNative("blabbrr-desktop", "tests::transfers::upload_default", { BLABBRR__EXTERNAL_UPLOADS_ENABLED: "true" }, "upload-default")
  await checkNative("blabbrr-desktop", "tests::transfers::zipline_uploads", { BLABBRR__EXTERNAL_UPLOADS_ENABLED: "true" }, "zipline")
  await checkNative("blabbrr-desktop", "tests::transfers::gofile_uploads", { BLABBRR__EXTERNAL_UPLOADS_ENABLED: "true", BLABBRR__EXTERNAL_UPLOAD_PROVIDERS: "chibisafe,gofile" }, "gofile")
  await checkNative("blabbrr-desktop", "tests::transfers::s3_uploads", { BLABBRR__EXTERNAL_UPLOADS_ENABLED: "true" }, "s3")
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
