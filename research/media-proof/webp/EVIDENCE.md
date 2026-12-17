# Issue #139 Proof Evidence: Lossy WebP & Cleaned PNG in Rune, Chromium, and WebKit

## Tested Revision & Environment

- **Base revision**: `f5a2bddd6b3c436b2bb72d58af9863dd9961947f` (`origin/main`)
- **Branch**: `research/webp-proof`
- **Host**: Linux `7.3.6-17-omarchy` `x86_64` (10 cores; measurements taken under concurrent host build load — relative comparisons hold, idle-machine timings are faster)
- **Toolchains & browsers**:
  - Rust `1.100.1` / Cargo `1.100.1`, Node `v26.14.0`, pnpm `11.1.2`, Go `1.27.5`
  - Chromium `159.0.8154.58` (`HeadlessChrome/159.0.0.0`)
  - Playwright WebKit `27.2` (`webkit-2388`, Linux WPE/Skia backend)
- **Independent decoders & inspectors**:
  - ImageMagick `7.1.2-36` (`libwebp 1.6.0`, `libpng 1.6.59`, `libjpeg-turbo 3.2.1`, `lcms2`)
  - FFmpeg `ffprobe` (`libavcodec`)
  - Go `golang.org/x/image/webp` (`v0.48.0`) + stdlib `image/png`
  - Custom zero-dependency RIFF/WebP and PNG binary chunk parser + raw & zlib-inflated marker scanner (`research/media-proof/verify/inspect.mjs`)

## Summary Verdict (159 / 159 Independent Checks Passed)

| Suite | Passed | Quality Sweep Monotonic | Originals Untouched (29 SHA-256) | Independent Decoders |
| --- | --- | --- | --- | --- |
| Rune Rust prototype (`libwebp-sys 0.14.5` / `libwebp 1.6.0` + `moxcms 0.8.2` + `fast_image_resize 6.2.0`) | **47 / 47** | Yes (text & 12 MP photo) | Yes | ImageMagick, ffprobe, Go `x/image` (36 files, 0 failures) |
| Chromium 159 (native `OffscreenCanvas` in Web Worker) | **45 / 45** | Yes (text & 12 MP photo) | Yes | ImageMagick, ffprobe, Go `x/image` (32 files, 0 failures) |
| Chromium 159 (forced `@jsquash/webp` SIMD WASM fallback in Worker) | **11 / 11** | Yes (text) | Yes | ImageMagick, ffprobe, Go `x/image` (11 files, 0 failures) |
| Playwright WebKit 27.2 (native `OffscreenCanvas` in Web Worker) | **45 / 45** | Yes (text & 12 MP photo) | Yes | ImageMagick, ffprobe, Go `x/image` (35 files, 0 failures) |
| Playwright WebKit 27.2 (forced `@jsquash/webp` SIMD WASM fallback in Worker) | **11 / 11** | Yes (text) | Yes | ImageMagick, ffprobe, Go `x/image` (11 files, 0 failures) |

## Recommended Codec Path

1. **Shared policy (`web/src/core/media/policy.ts`)**
   - Keep format/quality/edge policy, container/animation sniffing (`acTL`, multi-frame GIF, `VP8X`/`ANIM`), **container truncation checks** (`validateContainerComplete`), HDR markers (`hdrgm:` / PNG `cICP`), dimension/pixel/size bounds, neutral random naming (`[a-z2-7]{16}.<ext>`), and post-encode byte verification (`verifyEncodedBytes` requiring `VP8 ` for lossy WebP) in pure TypeScript with zero browser globals so both clients and both destination types (built-in and external) share one contract.
2. **Rune desktop (`native/desktop`)**
   - **Recommended**: `libwebp-sys 0.14.5` (MIT bindings + bundled Google `libwebp 1.6.0`, BSD-3-Clause, static C build via `cc`) + `moxcms 0.8.2` (BSD-3-Clause OR Apache-2.0, **already in `native/Cargo.lock`**) + existing `image 0.25.10` (MIT OR Apache-2.0) for JPEG/PNG/GIF/WebP decode and fresh PNG encode.
   - **Recommended optional speed-up**: `fast_image_resize 6.2.0` with **`features = ["only_u8x4"]`** (MIT OR Apache-2.0). Cuts 12 MP downscale+encode time by **1.9×–2.4×** (`1.61s` vs `3.01s` under load; `1.12s` vs `2.68s` on lighter run) while keeping its stripped binary cost to `+910 KiB` (vs 4× larger rlib without `only_u8x4`).
   - **Enable `use_sharp_yuv = 1`** in `libwebp`: measurably sharper red-on-white 14px text on UI screenshots (SSIM `0.9951` vs `0.9943` without sharp YUV; `+2.1 KB` on 2048×1152).
   - **Rejected Rust candidates**:
     - `image 0.25.10`'s built-in `WebPEncoder` (`image-webp 0.2.5`): **lossless `VP8L` only** (proven by `image_crate_lossless_probe`: emitted `VP8L` `1,354 B`, rejected by `verifyEncodedBytes`).
     - `webp 0.3.1` (`MIT OR Apache-2.0`): pins stale `libwebp-sys 0.9.3` (older bundled libwebp). Calling `libwebp-sys 0.14.5` directly via ~45 lines of safe wrapper gives current `libwebp 1.6.0` and explicit `use_sharp_yuv` / `method` / `WEBP_ENCODER_ABI_VERSION` control.
     - `zenwebp 0.5.0`: pure Rust, but dual-conjunction license **`(AGPL-3.0-only OR LicenseRef-Imazen-Commercial) AND (MIT OR Apache-2.0)`** — incompatible with blabbrr's `GPL-2.0-or-later` without AGPL-3.0 network-source obligations or a commercial license.
3. **Web app & installed PWA (`web/`)**
   - **Recommended**: Dedicated Web Worker (`concurrency = 1`) using `createImageBitmap({ imageOrientation: "from-image", colorSpaceConversion: "default" })` + `OffscreenCanvas` (`colorSpace: "srgb"`), trying native `convertToBlob({ type: "image/webp", quality })` first and **verifying actual bytes** (`verifyEncodedBytes`). On native failure or silent PNG substitution (expected on Apple CoreGraphics / Mobile Safari if unsupported), lazy-load **`@jsquash/webp@1.5.0` encoder-only SIMD WASM** (`webp_enc_simd.wasm` + `webp_enc_simd.js`) inside the worker.
   - **Why SIMD-only is sufficient**: `web/vite.config.ts` already targets `es2023` (Chrome 110+, Safari 16.4+, Firefox 115+), and WebAssembly SIMD shipped in Chrome 91+, Safari 16.4+, Firefox 89+. Shipping SIMD-only cuts embedded WASM growth in half (`384 KB` raw / `137 KB` gzip vs `704 KB` raw / `261 KB` gzip).
   - **Important WebKit/Safari engineering guards proven by this harness**:
     1. **Explicit `OffscreenCanvas` release**: Setting `canvas.width = 0; canvas.height = 0` in `finally` cut Playwright WebKit `WPEWebProcess` RSS from **2.87 GB -> 1.03 GB** during 12/24/48 MP runs. Essential for iOS Mobile Safari JetSam limits.
     2. **Pre-decode container truncation guard (`validateContainerComplete`)**: Both **Playwright WebKit** and **Rune's `zune-jpeg` (`image 0.25.10`)** silently decoded `corrupt-truncated.jpg` (truncated at 25%, no `FF D9` EOI) into a **solid black 640×480 image** instead of throwing. Validating SOS+EOI (JPEG), `IEND` (PNG), and RIFF length (WebP) before decode stopped it in `<1 ms` across all clients.
     3. **PWA Workbox caching**: Add a `CacheFirst` `runtimeCaching` rule in `web/vite.config.ts` for `/\/assets\/[^/]+\.wasm$/` (`maxEntries: 4`). Chromium/Firefox users download **0 KB** of WASM; Safari/iOS PWA users fetch `webp_enc_simd.wasm` (`123.5 KiB` gzip) once on first image upload and retain it offline.

## Codec Versions, Licenses, Build Steps & Size Growth

| Component | Version | License | Compatibility with `GPL-2.0-or-later` | Build / Packaging Notes |
| --- | --- | --- | --- | --- |
| `libwebp-sys` (Rune) | `0.14.5` (bundles `libwebp 1.6.0`) | `MIT` bindings + `BSD-3-Clause` (`libwebp`) | Compatible under GPL-2.0 or GPL-3.0 | Static C build via `cc` crate; zero new runtime `.so`/`.dylib` deps (`ldd` verified: `libc`, `libm`, `libgcc_s` only). Include `libwebp` BSD notice alongside `--font-licenses` / app notices. |
| `moxcms` (Rune) | `0.8.2` | `BSD-3-Clause OR Apache-2.0` | Compatible under GPL-2.0 (BSD-3-Clause) | **Already in `native/Cargo.lock`** via `image 0.25.10` and `rune-image`. Zero new crate. |
| `fast_image_resize` (Rune, optional) | `6.2.0` (`only_u8x4`) | `MIT OR Apache-2.0` | Compatible under GPL-2.0 (MIT) | Pure Rust with runtime SIMD dispatch; use `features = ["only_u8x4"]` to keep compile time & binary small. |
| `@jsquash/webp` (Web fallback, encoder-only) | `1.5.0` (prebuilt `libwebp 1.1.0` WASM) | `Apache-2.0` wrapper + `BSD-3-Clause` (`libwebp`) | Compatible under GPL-3.0 (`web/package.json` already ships `Apache-2.0` via `class-variance-authority`) | No Emscripten step in CI; copy/import `codec/enc/webp_enc_simd.{js,wasm}` lazily in worker. Caveat: ships prebuilt `libwebp 1.1.0` (encoder-only on trusted browser-decoded RGBA pixels, never decodes untrusted WebP; self-built `libwebp 1.6.0` Emscripten WASM is an optional pure BSD-3-Clause follow-up if desired). |

### Measured Bundle & Binary Growth vs Base (`f5a2bdd`)

| Artifact | Base Size | Added Size | Notes |
| --- | --- | --- | --- |
| `web/dist` (total assets) | `3,393,524 B` (`3.24 MiB`) | `+384,230 B` raw (`+136,856 B` gzip) for SIMD WASM+JS, plus `+8,856 B` raw (`+2,820 B` gzip) for `core/media` and `~11.6 KB` (`3.5 KB` gzip) worker | Total lazy web assets `+405 KB` raw (`+143 KB` gzip); **0 B** added to initial `index-*.js` (`1,032.46 kB` raw / `318,036 B` gzip) when loaded via worker + dynamic import. |
| Go `blabbrr` server binary (`CGO_ENABLED=0`, embeds `web/dist`) | `23,978,144 B` (`22.87 MiB`) | `~+405 KB` (`+1.7%`) | `web/embed.go` embeds raw `web/dist` uncompressed. If both SIMD + non-SIMD WASM were shipped, growth would be `~+725 KB` (`+3.0%`). |
| Rune Rust stripped binary (`strip=debuginfo`, Linux x86_64) | Measured isolated baseline (`image 0.25.10` + `moxcms 0.8.2`): `1,270,984 B` | **`+538,520 B` (`+526 KiB`)** for `libwebp-sys 0.14.5` (`libwebp 1.6.0`); **`+931,392 B` (`+910 KiB`)** optional for `fast_image_resize 6.2.0 (only_u8x4)` | Total `+1,469,912 B` (`+1.40 MiB`) with both, or `+526 KiB` with `libwebp-sys` alone. Zero new dynamic libraries (`AppImage` / `.dmg` packaging unchanged). |

## Key Quantitative Evidence Across Clients

### Quality Sweep & Mode Comparison

| Fixture (source size) | Mode / Setting | Rune (`libwebp 1.6.0`) | Chromium Native | Chromium WASM (`1.1.0`) | WebKit Native (WPE) | WebKit WASM (`1.1.0`) |
| --- | --- | --- | --- | --- | --- | --- |
| `screenshot-text.png` (2560×1440, `131,002 B`) | WebP q50 (2048×1152) | `28,474 B` | `25,982 B` | `26,498 B` | `27,862 B` | `28,548 B` |
| | WebP q70 (2048×1152) | `31,920 B` | `28,736 B` | — | `30,852 B` | — |
| | **WebP q85 (2048×1152)** | **`40,894 B`** (SSIM `0.9951`) | **`36,492 B`** (SSIM `0.9934`) | **`38,004 B`** (SSIM `0.9942`) | **`39,112 B`** | **`40,794 B`** |
| | WebP q95 (2048×1152) | `61,484 B` | `52,162 B` | `54,514 B` | `57,136 B` | `59,410 B` |
| | **Orig-Res PNG (2560×1440)** | `222,798 B` (`40 ms`) | `206,074 B` (`123 ms`) | — | `145,452 B` (`3.70 s`) | — |
| `photo-12mp.jpg` (4000×3000, `1,605,752 B`) | WebP q50 (2048×1536) | `72,422 B` | `67,566 B` | — | `72,152 B` | — |
| | WebP q70 (2048×1536) | `106,948 B` | `100,886 B` | — | `105,958 B` | — |
| | **WebP q85 (2048×1536)** | **`234,578 B`** (`1.61 s`) | **`204,874 B`** (`1.13 s`) | **`220,300 B`** (`1.58 s`) | **`228,964 B`** (`6.10 s`) | **`253,392 B`** (`16.8 s`) |
| | WebP q95 (2048×1536) | `687,366 B` | `633,446 B` | — | `794,224 B` | — |
| | **Orig-Res PNG (4000×3000)** | `17.33 MB` (`0.64 s`) | `20.55 MB` (`1.33 s`) | — | `15.86 MB` (`43.7 s`) | — |
| `photo-24mp.jpg` (6000×4000, `2.92 MB`) | **WebP q85 (2048×1365)** | **`219,596 B`** (`2.04 s`) | **`191,380 B`** (`1.14 s`) | **`207,362 B`** (`1.24 s`) | **`208,662 B`** (`6.01 s`) | **`229,244 B`** (`15.4 s`) |
| | Orig-Res PNG (6000×4000) | Refused `output-too-large` (`>25 MiB`, `1.95 s`) | Refused `output-too-large` (`2.41 s`) | — | Refused `output-too-large` (`69.9 s`) | — |
| `photo-48mp.jpg` (8000×6000, `5.46 MB`) | **WebP q85 (2048×1536)** | **`240,892 B`** (`3.38 s`) | **`201,448 B`** (`1.43 s`) | **`224,564 B`** (`1.76 s`) | **`221,862 B`** (`10.2 s`) | **`257,802 B`** (`25.6 s`) |
| | Orig-Res PNG (8000×6000) | Refused `output-too-large` (`>25 MiB`, `2.57 s`) | Refused `output-too-large` (`4.33 s`) | — | Refused `output-too-large` (`179.8 s`) | — |

### Color, Orientation, Alpha, HDR, Metadata, Responsiveness & Safety

- **All 8 EXIF orientations (`orient-1.jpg`..`orient-8.jpg`, including mirrors 2/4/5/7)**: 8/8 upright `640×480` across Rune, Chromium, and WebKit (verified by quadrant color + asymmetric "F" glyph test).
- **No enlargement (`home-front-door-2026-11-15-oslo.jpg`, `640×480`)**: stayed `640×480` in all 5 suites; output names matched `^[a-z2-7]{16}\.(webp|png)$` with zero leakage of `oslo` or date.
- **Display P3 -> sRGB (`p3-wide.jpg`, `p3-wide.png`)**: `lcms2` sRGB reference mid-red swatch is `[217, 42, 52]` (untagged P3 `[200, 60, 60]`).
  - Rune (`moxcms 0.8.2`): `[218, 41, 51]`, `meanAbsDiff = 0.564/255` (JPEG) / `0.557/255` (PNG), source ICC stripped.
  - Chromium & WebKit: `[217, 42, 51]`, `meanAbsDiff = 0.511/255` (native) / `0.527/255` (WASM); source ICC description string (`SYNTH_ICC_DESC_DISPLAY_P3_SECRET`) 100% removed (native Skia emits only a generic 456-byte sRGB `ICCP` chunk; Rune and WASM emit none).
- **Transparency (`alpha-edges.png`, `1024×768`)**: all 5 suites emit `VP8X + ALPH + VP8 ` (WebP) and RGBA PNG with exact `bgAlpha=0`, `halfAlpha=128`, `solidAlpha=255`.
- **HDR -> SDR**:
  - `hdr-ultrahdr.jpg` (SDR primary + `hdrgm` gain map): all 5 suites set `hdrDowngraded = true`, strip gain map and `hdrgm` XMP completely, and match the SDR primary reference (`meanAbsDiff = 0.505–0.609/255`, `PSNR = 45.75–46.24 dB`).
  - `hdr-pq-cicp.png` (PNG `cICP` SMPTE ST 2084 PQ without verified tone map): safely stopped in `<1 ms` with `hdr-render-failed` and `offerOriginal: true` (zero bytes produced).
- **Metadata stripping**: 0 hits across all 14 synthetic markers (EXIF GPS, XMP GPS, camera make/model/serial, timestamp, JPEG COM, IPTC, XMP creator, PNG `tEXt`/`zTXt`/`iTXt`/`tIME`/`eXIf`, source ICC description, trailing bytes, revealing filename) in raw bytes and zlib-inflated chunks across all 159 checks.
- **Silent encoder substitution caught**:
  - Rune: `image 0.25.10` `WebPEncoder` emitted `VP8L`, caught and rejected by lossy check.
  - Chromium & WebKit (`silent-fallback-caught`): simulated `convertToBlob` returning `image/png` was caught and automatically routed to `@jsquash/webp` SIMD WASM, producing verified `VP8 ` WebP (`1,584 B`).
- **Animated / malformed / oversized refusals + working controls**:
  - Animated GIF, APNG (`acTL`), animated WebP (`ANIM`/`VP8X`): refused with `animated-image` (`offerOriginal: true`); static GIF/PNG/WebP controls succeeded.
  - `corrupt-empty.jpg`, `corrupt-truncated.jpg`, `mislabeled-html.jpg`, `oversized-dims.png` (`24000×24000`): refused in `<2 ms` without allocating full pixel buffers; `mislabeled-png-as-jpg.jpg` sniffed as PNG and prepared cleanly.
- **UI responsiveness, batching & cancellation**:
  - Chromium Worker: `maxRafGapMs = 16.7–33.4 ms` even during 48 MP encode; batch of 3 cancelled at index 1 completed item 0 (`204,874 B`) and cancelled items 1–2 in `<0.1 ms` with `draftIntact = true`.
  - WebKit Worker: `draftIntact = true`, batch cancellation succeeded; WPE WebKit software path showed higher frame gaps (`129–295 ms` under load).
  - Rune: worker thread (`concurrency = 1`), peak RSS `181 MiB` (12 MP), `320 MiB` (24 MP), `618 MiB` (48 MP PNG); cancelled item stopped in `0.16 ms`.

## Gaps Requiring MacBook / Apple Hardware

Linux Playwright WebKit (`WPE/Skia`) **cannot** prove Apple WebKit (`CoreGraphics` / iOS Mobile Safari) behavior:

1. **Mobile Safari in iOS Simulator** (required minimum by `#139`):
   - Verify whether Mobile Safari `OffscreenCanvas.convertToBlob({ type: "image/webp" })` succeeds natively or falls back to `image/png` (confirming our WASM fallback triggers and succeeds on iOS).
   - Record actual format, dimensions, and metadata supplied by the iOS photo picker and clipboard before processing.
   - Run 12, 24, and 48 MP stills (including Display P3 JPEG -> sRGB) in both cleaned modes, plus batches, cancellation, and JetSam memory pressure/recovery (especially Original-resolution PNG on 24/48 MP where Safari canvas limits ~16.7 MP on older/mobile WebKit may apply!).
2. **Authorized physical iPhone** (if accessible, reported separately from simulator):
   - Same checks under real iPhone memory pressure and photo library picker.
3. **macOS arm64 Rune binary delta** (optional verification):
   - Confirm `libwebp-sys 0.14.5` NEON C build and stripped binary delta on `Darwin arm64` (`blabbrr.app` / `.dmg`).

## Reproducing Offline

```bash
node research/media-proof/fixtures/generate-webp-fixtures.mjs
cargo run --release --manifest-path research/media-proof/rune/Cargo.toml
PLAYWRIGHT_BROWSERS_PATH=~/.cache/agent-scratch/blabbrr-uploads/webp/pw-browsers \
  PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS=1 \
  node research/media-proof/web/run-browser-proof.mjs
node research/media-proof/verify/verify-all.mjs
go run research/media-proof/verify/go-decode-check.go \
  ~/.cache/agent-scratch/blabbrr-uploads/webp/{rune,chromium-native,chromium-wasm,webkit-native,webkit-wasm}-out
```
