import "../web/e2e/activity.mjs"
import { checkNative, verifyFixtures } from "./fixtures.mjs"

await checkNative("blabbrr-desktop", "tests::account_with_the_demo", {}, "gate")
await checkNative("blabbrr-core", "tests::startup_only_reads_the_session", {}, "startup")
await checkNative("blabbrr-desktop", "tests::conversations::everyday_chat", {}, "conversations")
await checkNative("blabbrr-desktop", "tests::direct::switch_from_soju", {}, "direct")
await checkNative("blabbrr-desktop", "tests::storage::history_settings", { BLABBRR_STORAGE_BUDGET: "1" }, "storage")
await checkNative("blabbrr-desktop", "tests::chat_with_the_demo", {}, "chat")
await verifyFixtures()
