# blabbrr clients

Put new rules in tests, types or lints. Do not add a row or paragraph here.

Use local fixtures or the IRC simulator. Before committing or pushing, check what changed. Skip tests for docs, agent instructions or skills alone. Run `make parity` before a release and in the background for broad client or harness changes. Keep timing checks on an idle machine.

Put shared behavior in `web/src/core/session` or `web/src/core/presentation`. Exercise new shared controls in Chromium and Rune. Compare new layouts in Meridian on both sides of each affected breakpoint. Keep tracker wording and derived hints out of phone clients.

Support older clients and servers for 12 months. Preserve released meanings and saved values for omitted fields. Hide unlisted features. Cover new requests, answers and events in `compat/script.mjs` only when supported.

When the server sends an unknown value, keep the rest of the answer usable. In `web/src/protocol`, use `known` for a safe fallback or `recognized` to skip an item of unknown kind. Use `strict` to reject the answer if a guess could delete, upload or expose data. Never send a fallback to the server.

Fix the code on compatibility failures. Never edit a compatibility test or raise a minimum version without a maintainer’s approval.

See `docs/agents/` for GitHub issues, triage labels and domain guidance.
