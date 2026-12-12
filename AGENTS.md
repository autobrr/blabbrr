# blabbrr clients

Run `make parity` from the repository root with Node, pnpm, Go, Rust and Chromium installed. Set `BLABBRR_CHROMIUM` if Chromium is outside the paths in `web/e2e/browser.mjs`. The Linux and macOS jobs run the same check against a disposable local IRC simulator. Keep tests on that simulator or on local fixtures.

Cargo builds the TypeScript client into the Rust binary. Rune draws the desktop UI. The browser and operating system supply their own storage, transport, focus, clipboard and notification adapters.

| Decision | Enforcement |
| --- | --- |
| Put behavior shared by the two clients in the session or presentation modules under `web/src/core`. Keep platform details in the adapters. | The web import rules restrict core dependencies. Rust tests run the same bundled code in QuickJS. Review whether a new rule belongs in core. |
| When a feature needs a new control, exercise it through both renderers. | TypeScript checks the API map, preference choices and Jump to icons. Rust rejects unused API bindings and unhandled actions. The simulator exercises the controls that its scripts reach. |
| Check layout changes in Meridian at both sides of each affected breakpoint. Add new surfaces to the comparison. | `web/e2e/client-parity.mjs` measures Chromium. Rune compares dock, header, sidebar control, transcript and composer bounds, message width and line height across text sizes. It also compares the bounds of Settings, Search, Jump to and Add a network. Review font rendering and the contents of each dialog separately. |
| Keep the reader on the same message when paging, receiving a live line or returning to a room. | The headless Rune test checks the position of a visible message before and after each operation. |
| Use the theme compiler for native colors. | The clients compare the brand, caption, sidebar, active room and header border for every theme, mode and accent in the catalog. Other colors need visual review. |
| Resolve room actions against the network and room together. | The simulator exercises room mute, network mute and unmuting a network from a room. |
| Keep link preview choices, card shapes and Undo in sync. | Both clients render article, picture and text cards from local fixtures and undo site and room changes. The comparison allows text-only card width to vary with the font. |
| Keep soju selection in the shared picker. | Chromium and Rune compare the import action with two, one and zero networks selected. Rune imports one through the simulator, connects and checks that it cannot be imported again. |
| Let the server decide which alerts to send. | Go tests compare grouped web push and desktop alerts, including read cancellation and stream opt-in. Rust tests cover reconnects and the macOS bundle. Test system permissions, banners and clicks separately. |
| Use the shared draft edit when clicking a member or choosing Mention. | Chromium checks empty and existing drafts. Rune exercises the member list, the secondary menu, composer focus and trailing whitespace. |
| Use single-line form inputs for credentials and keep the multiline composer separate. | The macOS and Linux simulator tests paste a disposable password, press Return and wait for the signed-in chat to reconnect. |
| Keep macOS window buttons in the native title bar. | The macOS chat test checks that the window controls take no space inside the client. |
| Preview network moves within each sidebar group and save the shared order only on drop. | `make parity` checks the lift and neighboring rows before release in Chromium and Rune. Rune also checks Escape, drop and the web threshold for distinguishing clicks from drags. |
| Keep member search, counts, empty states and grouping in the shared member list. Use one Rune renderer for the dock and slide-out panels. | Roster tests check the 12-person boundary and a shrinking list. Chromium and Rune compare the header, count, scroller and rows at all text sizes. Rune scrolls and filters before selecting a member. |
| Keep moderation choices, scope masks, confirmation defaults and submitted fields in the shared presentation module. | Chromium and Rune compare operator menu order, dialog titles, width, masks, reason limits and the kick option. The simulator checks voice changes, cancellation and preserved drafts. |
| Build the network menu from shared commands and use the same group order for dragging, keys and menu moves. | TypeScript requires an icon and handler for every command. Rust matches the generated enum. Chromium and Rune compare menu items and move a network from the last position. Rune also checks disconnect, cancel and removal on a disposable network. |
