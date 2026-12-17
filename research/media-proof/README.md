# Media Preparation Proof Harness (`#139` WebP & `#140` HEIC)

Offline, reproducible proof harness for client-side image preparation in Rune (Rust) and the web app (Chromium and WebKit). Kept outside `web/e2e` so `native/browser.mjs` parity inventory remains unchanged.

## Shared policy sketch

- `web/src/core/media/policy.ts` (`web/src/core/media/index.ts`, `web/src/core/media/policy.test.ts`)
  - Defines `MediaMode`, `OutputFormat`, `ImagePolicy`, `MediaLimits`, `PreparedMedia`, `PrepareFailure`, and `MediaAdapter`.
  - Pure binary helpers: `detectContainer` (JPEG, PNG/APNG `acTL`, GIF/animated GIF, WebP/animated `ANIM`/`VP8X`, HEIC `ftyp` brands), `detectHdrMarkers` (JPEG UltraHDR/gain-map XMP, PNG `cICP` PQ/HLG), `fitWithinEdge` (aspect-preserving, no enlargement), `validateInputSize`, `validateDimensions`, `verifyEncodedBytes` (catches silent PNG substitution and lossless `VP8L` when lossy `VP8 ` is required), and `randomUploadName`.
  - Registered in `web/scripts/lint/graph.mjs` as `"core/media"` with zero browser globals or runtime package dependencies so both Web and Rune/QuickJS can share it.

## Folder layout

```
research/media-proof/
  README.md          This layout contract and reproduction commands
  fixtures/          Offline synthetic fixture generators (write outputs to ~/.cache/agent-scratch/blabbrr-uploads/<topic>/fixtures/)
  verify/            Independent decoders, binary chunk/marker parser, metadata leakage scanner, PSNR/SSIM/color-delta verifier
  web/               Web Worker + local harness page + Playwright runner (Chromium + WebKit, native + WASM fallback)
  rune/              Standalone Rust proof crate (keeps native/Cargo.lock clean; binary delta measured separately)
  webp/              #139 evidence report and summary data (no large binaries)
  heic/              Reserved for #140 HEIC proof scripts/evidence extending the shared policy, fixtures/, verify/, web/, and rune/
```

## Scratch outputs (never committed)

- `#139` WebP fixtures, decoded outputs, logs: `~/.cache/agent-scratch/blabbrr-uploads/webp/`
- `#140` HEIC fixtures, decoded outputs, logs: `~/.cache/agent-scratch/blabbrr-uploads/heic/`
