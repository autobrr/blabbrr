# blabbrr clients

Run `make parity` from the repository root with Node, pnpm, Go, Rust and Chromium installed. Set `BLABBRR_CHROMIUM` if Chromium is outside the paths in `web/e2e/browser.mjs`. The check starts a disposable local IRC simulator. Keep tests on that simulator or on local fixtures.

Cargo builds the TypeScript client into the Rust binary. Rune draws the desktop UI. The browser and operating system supply their own storage, transport, focus, clipboard and notification adapters.

| Decision | Enforcement |
| --- | --- |
| Put behavior shared by the two clients in the session or presentation modules under `web/src/core`. Keep platform details in the adapters. | The web import rules restrict core dependencies. Rust tests run the same bundled code in QuickJS. Review whether a new rule belongs in core. |
| When a feature needs a new control, exercise it through both renderers. | The TypeScript API map, Rust compiler and exhaustive action matches catch missing bindings. The simulator checks that controls work. A binding alone cannot prove that users can reach it. |
| Check layout changes in Meridian at both sides of each affected breakpoint. Add new surfaces to the comparison. | `web/e2e/client-parity.mjs` measures Chromium. The Rune test compares panel, transcript and composer geometry at the same sizes. Review typography and visual details outside those measurements. |
