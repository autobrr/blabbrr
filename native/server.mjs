import assert from "node:assert/strict"

import { run } from "./fixtures.mjs"

const required = {
  archtest: ["TestEveryChannelSendCanGiveUp", "TestStuckSendsAreFound"],
  simnet: ["TestChurnKeepsDemoRoles"],
  ircconn: ["TestSayThroughSojuWithoutUpstreamLabels", "TestSayConfirmsOnThePlainEchoAfterLabelsDisappear", "TestSayTracksLabelsAndReplyTagsAcrossUpstreamChanges"],
  autobrr: ["TestAutobrrKeepsMonitoringAfterNickRegistrationAndRestart", "TestAutobrrLogsRefusalsWithoutPasswordsOrRepeatedWarnings"],
  api: [
    "TestAutobrrWarnsBeforeRevokingTheCurrentGrant",
    "TestNotificationsOnlyReachListeningStreamsAndDoNotAdvanceHistory",
    "TestOIDCSignIn",
    "TestRuneOIDC",
    "TestPushFollowsTheSignedInDevice",
    "TestContractRoutes",
  ],
  push: [
    "TestWithNoDeviceNothingIsSentAndNothingFails",
    "TestSeveralMentionsInOneChannelPushOnceWithTheNewest",
    "TestADesktopAlertsWithoutWaitingForThePhoneHold",
    "TestALineThatIsReadInTimeDoesNotNotify",
    "TestOnlyALineForMeInAChannelThatIsNotMutedNotifies",
    "TestContractPushAlert",
  ],
}
const packages = Object.keys(required).map(name => "./internal/" + name)

async function check(options, read) {
  const output = []
  try {
    await run(["go", "test", "-json", ...options, ...packages], {}, line => {
      const event = JSON.parse(line)
      if (event.Output) output.push(event)
      if (event.Action === "skip") {
        for (const line of output) {
          if (line.Package === event.Package && line.Test === event.Test) process.stderr.write(line.Output)
        }
      }
      read(event.Package?.split("/").at(-1), event)
    })
  } catch (error) {
    for (const event of output) process.stderr.write(event.Output)
    throw error
  }
}

const expected = new Set()
await check(["-list", "^Test"], (pkg, { Output }) => {
  if (Output?.startsWith("Test")) expected.add(pkg + "/" + Output.trim())
})
for (const [pkg, tests] of Object.entries(required)) {
  for (const test of tests) assert(expected.has(pkg + "/" + test), "Missing parity test " + pkg + "/" + test)
}

const passed = []
const skipped = []
await check(["-count=1"], (pkg, { Action, Test }) => {
  if (Action === "skip") skipped.push(pkg + "/" + (Test ?? "*"))
  if (Action === "pass" && Test?.startsWith("Test") && !Test.includes("/")) passed.push(pkg + "/" + Test)
})
assert.deepEqual(skipped, [], "Skipped server tests")
assert.deepEqual(passed.sort(), [...expected].sort(), "Run every server test exactly once")
console.log("All " + passed.length + " server tests passed")
