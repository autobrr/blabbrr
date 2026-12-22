import { RuleTester } from "eslint"
import tseslint from "typescript-eslint"
import { describe, it } from "vitest"

import { serverVersions } from "./server-versions.mjs"

RuleTester.describe = describe
RuleTester.it = it

const compared = [{ messageId: "compared" }]

new RuleTester().run("server-versions", serverVersions, {
  valid: [
    "if (state.support.pins) show()",
    "show(state.outdated)",
    { code: 'type Internal = "setUp" | "serverVersion"', languageOptions: { parser: tseslint.parser } },
  ],
  invalid: [
    { code: "api.serverVersion().then(show)", errors: compared },
    { code: "api['serverVersion']().then(show)", errors: compared },
    { code: "if (setup.minimumClientVersion > '1.0.0') show()", errors: compared },
    { code: "const { minimumServerVersion: needs } = build", errors: compared },
  ],
})
