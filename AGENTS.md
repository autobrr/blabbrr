# blabbrr clients

Run `make parity` from the repository root with Node, pnpm, Go, Rust and Chromium installed. Set `BLABBRR_CHROMIUM` if Chromium is outside the paths in `web/e2e/browser.mjs`. The check starts a disposable local IRC simulator. Keep tests on that simulator or on local fixtures.

Cargo builds the TypeScript client into the Rust binary. Rune draws the desktop UI. The browser and operating system supply their own storage, transport, focus, clipboard and notification adapters.

| Decision | Enforcement |
| --- | --- |
| Put behavior shared by the two clients in the session or presentation modules under `web/src/core`. Keep platform details in the adapters. | The web import rules restrict core dependencies. Rust tests run the same bundled code in QuickJS. Review whether a new rule belongs in core. |
| When a feature needs a new control, exercise it through both renderers. | TypeScript checks the API map, preference choices and Jump to icons. Rust rejects unused API bindings and unhandled actions. The simulator exercises the controls that its scripts reach. |
| Check layout changes in Meridian at both sides of each affected breakpoint. Add new surfaces to the comparison. | `web/e2e/client-parity.mjs` measures Chromium. Rune compares dock, header, transcript and composer bounds, message width and line height across text sizes. It also compares the bounds of Settings, Search, Jump to and Add a network. Review fonts, colors and the contents of each dialog separately. |
| Keep the reader on the same message when paging, receiving a live line or returning to a room. | The headless Rune test checks the position of a visible message before and after each operation. |
