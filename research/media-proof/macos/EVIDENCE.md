# Apple-Platform Media Proof Evidence (`#139` Lossy WebP & `#140` Local HEIC Decoding)

## Tested Revision & Environment

- **Base commits merged**: `origin/research/heic-proof` (`cec28762`) + `origin/research/webp-proof` (`2d9185a5`) -> merge base `edb2c6bf` on branch `research/media-proof-macos`
- **Host**: macOS `27.0.1` (Build `26A434`), Apple Silicon `arm64`
- **Apple SDK & Browsers**:
  - Xcode `27.2` (Build `27B52`), macOS Safari `27.0.1`
  - iOS Simulator: `iPhone 18 Pro Max` (`iOS 27.0`), Mobile Safari `Version/27.0 Mobile/15E148 Safari/604.1` (`AppleWebKit/605.1.15`, driven via T3 `agent-device`)
  - Google Chrome `159.0.8154.59` (`arm64`, Playwright `playwright-core 1.65.2`)
- **Toolchains & Independent Verifiers**:
  - Rust `1.99.1` (`aarch64-apple-darwin` + isolated scratch `wasm32-unknown-unknown` stdlib), Node `v24`, pnpm `12.29.0`, Go `1.27.5 darwin/arm64`
  - Independent decoders: Apple `sips`, Apple `ImageIO` / `CoreGraphics`, Go `golang.org/x/image/webp` + stdlib `image/png` (`97/97` files verified, `0` failures), FFmpeg/ffprobe (`libavcodec` + `psnr`), `cwebp`/`dwebp`/`webpmux`, custom zero-dep RIFF/PNG chunk & marker scanner (`research/media-proof/verify/inspect.mjs`)

---

## Executive Summary

| Surface | Scope | Result | Key Takeaway |
| --- | --- | --- | --- |
| **Apple CoreGraphics / ImageIO (`macOS 27.0.1` & `iOS 27.0`)** | Native codec inventory | **WebP encode = `false`**, WebP decode = `true`; HEIC/HEICS/AVIF encode & decode = `true` | Confirms Linux Playwright WebKit (WPE/Skia) gave a false positive for native WebP encoding. `@jsquash/webp` SIMD WASM fallback is **mandatory** on Safari/iOS. |
| **Mobile Safari (`iOS 27.0` Simulator)** | `#139` WebP + 12/24/48 MP Display P3 | **35/35** cases + **6/6** 12/24/48 MP optimized WebP passed (`draftIntact=true`, `maxRafGapMs=43 ms`); **27/27** WebP outputs verified `VP8 ` & clean | CoreGraphics silently returns `image/png` on `OffscreenCanvas.convertToBlob('image/webp')` and `HTMLCanvasElement.toBlob('image/webp')`; worker caught it (`caughtSilentFallback=true`) and emitted verified `VP8 ` WebP via SIMD WASM. **New find**: CoreGraphics `convertToBlob('image/png')` injects a 68-byte `eXIf` chunk (`ColorSpace=1`, `PixelX/YDimension`) into every freshly-encoded PNG (see Finds). |
| **Mobile Safari (`iOS 27.0` Simulator)** | Photo Library Picker & Clipboard Paste | **5/5** picker (`accept="image/*"`), **1/1** picker (no `accept`), **1/1** Photos clipboard paste captured raw | iOS Photo Picker (both with and without `accept`) and Photos clipboard paste auto-transcode HEIC -> JPEG (`image/jpeg`) **while preserving GPS, EXIF, XMP, IPTC, camera make, orientation tag, Display P3 ICC, and Apple `AMPF` gain-map JPEG**. Client-side stripping + P3->sRGB is essential on iOS. |
| **Mobile Safari (`iOS 27.0` Simulator)** | `#140` Direct Native HEIC + `heic-rs` WASM | **19/19** direct native HEIC (`37.4–45.7 dB` vs ImageIO); **14/14** `heic-rs` SIMD WASM (`999 dB` vs native Rust) | Mobile Safari natively decodes `.heic` directly inside a Web Worker via `createImageBitmap(blob)` (`6–19 ms`), handling all 8 orientations, `clap`, Display P3, ISO 21496-1 `tmap` gain map, 10-bit PQ/HLG, and alpha. |
| **macOS `arm64` Rune — ImageIO vs `heic-rs` (D2 Hybrid)** | `#140` 31 HEIC cases (22 pass + 9 security/refusal) | **ImageIO: 31/31**, **`heic-rs`: 31/31** (`22/22` metadata-clean, `9/9` refused at `6–11 MiB`) | Proves macOS ImageIO meets the exact fidelity, HDR-to-SDR, P3, orientation, metadata, and security bar of hardened `heic-rs`, while using **6.5× less peak RSS (`88.9` vs `583.1 MiB`)** and **3.1× faster (`139` vs `429 ms`)** on 48 MP Optimized mode via `CGImageSourceCreateThumbnailAtIndex` at **~0 KiB** codec binary size. |
| **Hardened `heic-rs 0.1.5 + moxcms 0.8.2` WASM** | `#140` Browser WASM in Chrome `159` & Apple WebKit | **31/31** Chrome (`999 dB` vs native Rust, `3.2 ms` cold init); **14/14** Mobile Safari (`999 dB`, `5 ms` cold init) | **`421.1 KiB` raw / `173.4 KiB` gzip** (`+simd128`; baseline `423.0 KiB` / `174.1 KiB` gz) — **3.6× smaller** than `libheif-js 1.23.7` with full P3 CMS, 10-bit PQ/HLG tone map, `imir` fix, and 0-ms container guards. |
| **macOS `arm64` Rune — Lossy WebP** | `#139` 47 cases + Mach-O delta | **47/47** cases; Go `x/image` **35/35** (`0` failures); zero non-system dylibs (`otool -L`) | Stripped Mach-O delta: **`+308.6 KiB`** (`libwebp-sys 0.14.5` NEON) + **`+162.2 KiB`** (`fast_image_resize 6.2.0 only_u8x4`) = **`+470.8 KiB`** total (`12 MP` in `350 ms`, `48 MP` in `761 ms`). |

---

## 1. `#139` Apple-Platform WebP Proofs

### 1.1 CoreGraphics / Mobile Safari WebP Encode & Fallback

- **macOS `27.0.1` ImageIO codec inventory**: `CGImageDestinationCopyTypeIdentifiers()` does **not** include `org.webmproject.webp` (`encode: false`, `decode: true`).
- **iOS `27.0` Simulator Mobile Safari live canvas probe**:
  - `OffscreenCanvas.convertToBlob({ type: "image/webp", quality: 0.85 })` -> returned **`type: "image/png"`** (`292 B`, magic `89 50 4e 47 0d 0a 1a 0a...`).
  - `HTMLCanvasElement.toBlob("image/webp", 0.85)` -> returned **`type: "image/png"`** (`292 B`, magic `89 50 4e 47 0d 0a 1a 0a...`).
- **Worker fallback (`research/media-proof/web/worker.mjs` + `@jsquash/webp@1.5.0` `webp_enc_simd.wasm`)**:
  - Caught the silent PNG substitution (`caughtSilentFallback: true`) on every WebP case and produced verified lossy `VP8 ` WebP (`0` `VP8L`, `0` `EXIF`/`XMP `, `0` trailing bytes, `0` synthetic marker leaks).
  - **All 8 EXIF orientations**: `8/8` upright `640×480` (`25–81 ms`).
  - **Display P3 -> sRGB**: `p3-wide.jpg` mid-red `(200, 60, 60)` -> `[216, 42, 51, 255]` WebP / `[217, 42, 51, 255]` PNG (reference `[217, 42, 52]`).
  - **Alpha (`alpha-edges.png`)**: `bg=0`, `half=128`, `solid=255` exact in both WebP (`7,948 B`, `87 ms`) and PNG (`26,548 B`, `22 ms`).
  - **Monotonic quality sweep (`screenshot-text.png` `2560×1440` -> `2048×1152`)**: `q50 = 19,574 B` (`172 ms`), `q70 = 21,922 B` (`163 ms`), **`q85 = 28,170 B` (`169 ms`)**, `q95 = 40,750 B` (`171 ms`), vs original-res PNG `141,004 B` (`70 ms`).
  - **Batching, cancellation & UI responsiveness**: 3-item batch cancelled at index 1 completed item 0 (`28,170 B`, `163 ms`) and cancelled items 1–2 in `0 ms`; `draftIntact = true`; `maxRafGapMs = 43 ms`.
  - **Refusals & controls**: Animated GIF/APNG/WebP, HDR PQ `cICP` PNG, truncated/empty JPEG, mislabeled HTML, and oversized `24000×24000` PNG all refused before decode/transfer; static GIF/PNG/WebP and `mislabeled-png-as-jpg.jpg` controls succeeded.

### 1.2 iOS `27.0` Simulator Photo Library Picker & Clipboard Format/Metadata Inspection

Five synthetic fixtures (`orient-6.jpg`, `p3-wide.jpg`, `metadata_loaded.heic`, `hdr_apple_gainmap_tmap.heic`, `photo_12mp_4032x3024.heic`) were added to the Simulator Photos library via `xcrun simctl addmedia` and inspected **raw before any processing** when delivered to Mobile Safari:

| Input Source | Original Fixture | Delivered `File.name` & `File.type` | Container & Dims | Orientation Tag | Metadata Present Before Processing |
| --- | --- | --- | --- | --- | --- |
| `<input type="file" accept="image/*" multiple>` (Photo Library) | `photo_12mp_4032x3024.heic` (`4.2 MB`) | `photo_12mp_4032x3024.jpeg` (`image/jpeg`, `6,072,357 B`) | JPEG `4032×3024` | `1` | **EXIF, XMP, IPTC, Display P3 ICC, GPS, Camera Make/Serial all preserved** |
| `<input type="file" accept="image/*">` (Photo Library) | `metadata_loaded.heic` (`4.5 KB`) | `metadata_loaded.jpeg` (`image/jpeg`, `39,056 B`) | JPEG `1024×768` | `1` | **EXIF, XMP, IPTC, Display P3 ICC, GPS, Camera Make/Serial all preserved** |
| `<input type="file" accept="image/*">` (Photo Library) | `hdr_apple_gainmap_tmap.heic` (`4.2 KB`) | `hdr_apple_gainmap_tmap.jpeg` (`image/jpeg`, `54,639 B`) | JPEG `1024×768` (`AMPF` MPF header) | `1` | **EXIF, Display P3 ICC, Apple `AMPF` gain-map JPEG preserved** |
| `<input type="file" accept="image/*">` (Photo Library) | `orient-6.jpg` (`10 KB`) | `orient-6.jpeg` (`image/jpeg`, `11,249 B`) | JPEG `480×640` (unrotated!) | **`6`** | **EXIF (`Orientation=6`), XMP, IPTC, Camera Make preserved** |
| `<input type="file" accept="image/*">` (Photo Library) | `p3-wide.jpg` (`12 KB`) | `p3-wide.jpeg` (`image/jpeg`, `12,937 B`) | JPEG `640×480` | `1` | **EXIF, XMP, IPTC, Display P3 ICC, Camera Make preserved** |
| `<input type="file" multiple>` (no `accept`, Photo Library) | `hdr_apple_gainmap_tmap.heic` | `hdr_apple_gainmap_tmap.jpeg` (`image/jpeg`, `54,639 B`) | JPEG `1024×768` (`AMPF`) | `1` | Same auto-transcode to JPEG; EXIF + ICC preserved |
| iOS Photos app -> **Copy** -> Safari **Paste** | `metadata_loaded.heic` | `image.jpeg` (`image/jpeg`, `39,056 B`) | JPEG `1024×768` | `1` | **EXIF, XMP, IPTC, Display P3 ICC, GPS, Camera Make/Serial all preserved** |
| Safari `<img>` long-press -> **Copy** -> **Paste** | `metadata_loaded.heic` URL | `files = 0`, `items = [string: text/uri-list]` | URL string only | — | No image file on pasteboard (copies URL, not bitmap) |

**Key takeaway**: Even though iOS Photo Library picker ("Location Included" enabled by default) and Photos clipboard paste auto-transcode HEIC -> JPEG, **they retain GPS, EXIF, XMP, IPTC, camera identifiers, raw EXIF orientation (`6`), Display P3 ICC, and Apple `AMPF` gain maps**. Client-side preparation is mandatory on iOS.

### 1.3 Mobile Safari (`iOS 27.0` Simulator) 12 / 24 / 48 MP Display P3 Memory & JetSam Behavior

| Fixture (Display P3) | Optimized WebP q85 (`<=2048px`, WASM) | Original-Resolution PNG (Native Canvas) | P3 -> sRGB Mid-Red Check |
| --- | --- | --- | --- |
| `photo-12mp.jpg` (`4000×3000`, `7.0 MB`) | **PASS** `2048×1536`, `552,408 B`, `693 ms` | `4000×3000`, `29.93 MiB`, `702 ms` -> **rejected `>25 MiB` before transfer** | `[216, 42, 51]` (WebP) / `[217, 42, 51]` (PNG) |
| `photo-24mp.jpg` (`6000×4000`, `14 MB`) | **PASS** `2048×1365`, `363,786 B`, `738 ms` | `6000×4000`, `58.84 MiB`, `1,419 ms` -> **rejected `>25 MiB` before transfer** | `[215, 41, 49]` (WebP) / `[217, 42, 51]` (PNG) |
| `photo-48mp.jpg` (`8000×6000`, `28 MB`) | **PASS** `2048×1536`, `373,408 B`, `1,437 ms` | `8000×6000`, `115.51 MiB`, `2,827 ms` -> **rejected `>25 MiB` before transfer** | `[216, 42, 51]` (WebP) / `[217, 42, 51]` (PNG) |
| `photo_12mp_4032x3024.heic` (`4.2 MB`) | **PASS** `2048×1536`, `539,968 B`, `843 ms` | `4032×3024`, `29.08 MiB`, `719 ms` -> **rejected `>25 MiB` before transfer** | `[218, 41, 51]` (WebP) / `[219, 41, 51]` (PNG) |
| `photo_24mp_5712x4284.heic` (`8.3 MB`) | **PASS** `2048×1536`, `481,550 B`, `981 ms` | `5712×4284`, `57.47 MiB`, `1,416 ms` -> **rejected `>25 MiB` before transfer** | `[218, 41, 51]` (WebP) / `[219, 41, 51]` (PNG) |
| `photo_48mp_8064x6048.heic` (`16 MB`) | **PASS** `2048×1536`, `362,344 B`, `1,426 ms` | `8064×6048`, `112.23 MiB`, `2,764 ms` -> **rejected `>25 MiB` before transfer** | `[218, 41, 51]` (WebP) / `[219, 41, 51]` (PNG) |

**Simulator vs Physical iPhone JetSam caveat**: In the iOS `27.0` Simulator (`iPhone 18 Pro Max`), `OffscreenCanvas(8000, 6000)` succeeded without hitting the legacy 16.7 MP canvas area limit and produced non-blank sRGB pixels (`nonBlank: true`). However, the Simulator shares Mac host RAM; on a physical iPhone (6–8 GB RAM), an `8000×6000` full-resolution PNG simultaneously allocates ~192 MiB decoded bitmap + ~192 MiB canvas + ~115 MiB PNG blob (~500 MiB in WebContent) and **can still trigger physical iPhone JetSam** (and exceeds the 25 MiB upload ceiling anyway). Optimized WebP (`2048×1536` canvas = 12 MiB) is safe and fast (`0.69–1.44 s`), whereas Original-resolution PNG on >=24 MP photos on physical iOS needs hardware verification (and should guard against blank/oversized canvas allocation).

### 1.4 macOS `arm64` Rune WebP Benchmark & Stripped Mach-O Delta

- **Suite (`research/media-proof/rune`)**: **47/47 cases** passed; Go `golang.org/x/image/webp` + `image/png` verified **35/35** output files (`0` failures); `image 0.25.10` lossless probe emitted `VP8L` (`4,500 B`) and was rejected by `verify_lossy_webp`.
- **Dynamic library check (`otool -L`)**: `/usr/lib/libSystem.B.dylib` and `/usr/lib/libiconv.2.dylib` only (zero third-party `.dylib` dependencies).
- **Timings (Apple Silicon `arm64`, NEON)**:
  - `screenshot-text.png` (`2560×1440` -> `2048×1152` WebP q85): `130 ms` (`30,408 B`; sharp YUV off: `72 ms`, `29,050 B`; orig PNG: `4.8 ms`, `184,735 B`).
  - `photo-12mp.jpg` WebP q85: **`350 ms`** (`fast_image_resize`) vs **`655 ms`** (`imageops::resize`, **1.87× faster**).
  - `photo-24mp.jpg` WebP q85: **`421 ms`** (`402,868 B`).
  - `photo-48mp.jpg` WebP q85: **`761 ms`** (`370,318 B`).
- **Stripped Mach-O binary delta (`opt-level=3, lto="thin", strip=true`, `arm64`)**:
  - Isolated baseline (`image 0.25.10 + moxcms 0.8.2`): `1,162,656 B` (`1.11 MiB`)
  - `+ libwebp-sys 0.14.5` (`libwebp 1.6.0` NEON): `1,478,672 B` -> **`+316,016 B` (`+308.6 KiB`)**
  - `+ fast_image_resize 6.2.0 (only_u8x4)`: `1,644,720 B` -> **`+166,048 B` (`+162.2 KiB`)**
  - **Total WebP + fast resize delta on macOS `arm64`**: **`+482,064 B` (`+470.8 KiB`)** (3× smaller than x86_64 `+1.40 MiB` because `arm64` ships a single NEON ISA).

---

## 2. `#140` Apple-Platform HEIC Proofs & D2 (Hybrid) Verification

### 2.1 macOS Rune: Apple ImageIO (`CoreGraphics`) vs Hardened `heic-rs 0.1.5 + moxcms 0.8.2`

Implemented directly in Rust (`research/media-proof/heic/rust/src/imageio_macos.rs`) linking system `ImageIO`, `CoreGraphics`, and `CoreFoundation` frameworks (`~0 KiB` codec binary weight vs **`+437,264 B` / `+427.0 KiB`** for `heic-rs 0.1.5` on `arm64`), using `kCGImageSourceDecodeRequest = kCGImageSourceDecodeToSDR`, `kCGImageSourceShouldCache = false`, `kCGColorSpaceSRGB`, and `CGImageSourceCreateThumbnailAtIndex` (`WithTransform=true, MaxPixelSize=2048`) for Optimized mode.

All timings and peak RSS (`getrusage(RUSAGE_SELF)`) were measured in **isolated single-file processes** across 31 Apple-encoded & ISOBMFF-crafted HEIC fixtures (`22` pass + `9` security/refusal):

| Category / Fixture | ImageIO (`Orig` / `Opt`) | `heic-rs + moxcms` (`Orig` / `Opt`) | PSNR `ImageIO` vs `heic-rs` | PSNR `ImageIO` vs `sips` | Isolated Total Time (`IO Orig` / `IO Opt` vs `HR Orig` / `HR Opt`) | Isolated Peak RSS (`IO Orig` / `IO Opt` vs `HR Orig` / `HR Opt`) | Metadata Clean |
| --- | --- | --- | ---: | ---: | --- | --- | --- |
| `sdr_srgb_tiled_2048x1536.heic` | PASS (`2048×1536`) | PASS (`2048×1536`) | **49.1 dB** | **999.0 dB** | `147 ms` / `147 ms` vs `6.3 ms` / `6.3 ms` | `54.1` / `54.0` vs `31.9` / `31.9 MiB` | Both clean |
| All 8 orientations (`orient_rot0..270`, `fliph`, `flipv`, `rot90/270_fliph`) + `orient_rot90_with_exif` | **9/9 PASS** (`512×384`) | **9/9 PASS** (`512×384`) | **43.0–44.7 dB** | `999.0 dB` (`rot0`)* | `60–78 ms` vs `0.8–3.3 ms` (cold proc) | `19.8–20.1` vs `8.4–9.2 MiB` | Both clean |
| `crop_clap.heic` & `crop_clap_rot90.heic` | **2/2 PASS** (`320×240`) | **2/2 PASS** (`320×240`) | **43.4 / 43.0 dB** | **999.0 dB** (`clap`) | `58 ms` vs `0.8 ms` | `18.4` vs `8.4 MiB` | Both clean |
| `p3_icc_tiled.heic` & `metadata_loaded.heic` | **2/2 PASS** (`1024×768`) | **2/2 PASS** (`1024×768`) | **41.5 dB** | **999.0 dB** | `74–77 ms` vs `2.3–2.6 ms` | `27.5–27.8` vs `15.5–16.9 MiB` | **0 leaks** |
| `hdr_apple_gainmap_tmap.heic` (ISO 21496-1 `tmap`) | **PASS** (SDR primary) | **PASS** (SDR primary) | **40.8 dB** | **999.0 dB** | `66.5 ms` vs `2.4 ms` | `27.5` vs `15.7 MiB` | Both clean |
| `hdr_sdr_primary_gainmap.heic` (`auxC` `hdrgainmap`) | **PASS** (SDR primary) | **PASS** (SDR primary) | **42.3 dB** | **999.0 dB** | `68.3 ms` vs `2.3 ms` | `29.3` vs `16.3 MiB` | Both clean |
| `hdr_10bit_pq_bt2020.heic` & `hdr_10bit_hlg_bt2020.heic` | **2/2 PASS** (ColorSync SDR) | **2/2 PASS** (BT.2390 SDR) | `19.1 / 17.4 dB`† | **55.8 / 54.2 dB** | `66 / 61 ms` vs `19 / 16 ms` | `21.6` vs `9.1 MiB` | Both clean |
| `alpha_semitransparent.heic` | **PASS** (`max_abs_alpha=0`) | **PASS** (`max_abs_alpha=0`) | **39.0 dB** | **999.0 dB** | `66.7 ms` vs `1.1 ms` | `20.3` vs `8.8 MiB` | Both clean |
| **`photo_12mp_4032x3024.heic`** (Display P3 tiled) | **PASS** (`4032×3024` / `2048×1536`) | **PASS** (`4032×3024` / `2048×1536`) | **34.9 dB** | **999.0 dB** | `164` / **`103 ms`** vs `56` / `124 ms` | `168.2` / **`63.4 MiB`** vs `103.7` / `209.4 MiB` | Both clean |
| **`photo_24mp_5712x4284.heic`** (Display P3 tiled) | **PASS** (`5712×4284` / `2048×1536`) | **PASS** (`5712×4284` / `2048×1536`) | **35.0 dB** | **999.0 dB** | `227` / **`114 ms`** vs `119` / `216 ms` | `316.7` / **`74.9 MiB`** vs `205.5` / `344.8 MiB` | Both clean |
| **`photo_48mp_8064x6048.heic`** (Display P3 tiled) | **PASS** (`8064×6048` / `2048×1536`) | **PASS** (`8064×6048` / `2048×1536`) | **35.0 dB** | **999.0 dB** | `588` / **`139 ms`** vs `256` / `429 ms` | `426.9` / **`88.9 MiB`** vs `388.8` / `583.1 MiB` | Both clean |
| **9 Security / Refusal Cases** (`sequence_animated`, `mini_compact`, `oversized_ispe_bomb`, `oversized_grid_tile_bomb`, `malformed_bad_clap`, `malformed_truncated`, `mislabeled_{avif,jpeg,garbage}`) | **9/9 REJECTED** | **9/9 REJECTED** | — | — | `<1 ms` | **`6.0–11.4 MiB`** vs `6.0–6.2 MiB` | N/A |

- \*`sips -s format png` does **not** bake EXIF/HEIC orientation into pixels by default (it writes raw pixels and copies the orientation tag), whereas `imageio_macos.rs` applies orientation once via `orientation_ctm` / `kCGImageSourceCreateThumbnailWithTransform`.
- †On 10-bit PQ & HLG BT.2020, both paths produce clean, smooth, monotonic SDR tone-mapped ramps without midtone clipping; Apple ColorSync maps 100-nit reference white to ~`188/255` (matching `sips` at `54.2–55.8 dB`), whereas BT.2390 maps 203-nit white to ~`211/255`.
- On Apple's real ISO 21496-1 `tmap` gain-map HEIC (`hdr_apple_gainmap_tmap.heic`), patch centers matched across all 7 Display P3 patches within ±1–4 LSB (e.g., P3 `(220,50,40)` -> ImageIO `(240,14,19)` vs `heic-rs + moxcms` `(241,10,19)` vs LCMS2 `(241,9,19)`; P3 `(40,210,60)` -> `(0,214,1)` vs `(0,214,0)`; neutral `(180,180,180)` -> exact `(180,180,180)`), confirming **ImageIO cleanly renders the SDR primary without boosting highlights by the HDR gain map**.
- **Conclusion for D2 (Hybrid)**: The macOS ImageIO adapter meets the full `#140` fidelity, HDR-to-SDR, P3, metadata, and security bar with **zero HEVC licensing/binary cost** on macOS and **3.3×–6.5× lower peak memory** on 12/24/48 MP optimized uploads.

### 2.2 Hardened `heic-rs 0.1.5 + moxcms 0.8.2` WASM Build & Browser Verification

Built standalone `cdylib` (`research/media-proof/heic/wasm/`, `opt-level="z"`, LTO, `strip=true`, zero `wasm-bindgen` glue):

- **Baseline `wasm32-unknown-unknown`**: `433,148 B` (**`423.0 KiB`**) raw / `178,252 B` (**`174.1 KiB`**) gzip
- **SIMD128 (`-C target-feature=+simd128`)**: `431,233 B` (**`421.1 KiB`**) raw / `177,555 B` (**`173.4 KiB`**) gzip
  - **3.6× smaller raw / 3.0× smaller gzip** than `libheif-js 1.23.7` (`1,548 KiB` raw / `520 KiB` gzip), while fixing Display P3 CMS, 10-bit PQ/HLG tone mapping, `imir` mirroring, and pre-decode container/tile guards.

**Browser Worker results**:

| Browser | Passed | Cold WASM Init | Fidelity vs Native `heic-rs` | Fidelity vs Apple ImageIO | 12 / 24 / 48 MP (`optimized`) | Refusals & Cancellation |
| --- | --- | ---: | --- | --- | --- | --- |
| **Google Chrome `159.0.8154.59`** (`macOS arm64`, native `createImageBitmap(heic)=false`, `<img>=false`, WebCodecs HEVC=`true`) | **31 / 31** | **`3.2 ms`** (`simd128`) | **`999 dB`** (bit-exact on all opaque; `43.2 dB` alpha) | **`42.1–50.3 dB`** (SDR/P3/`tmap`/alpha); `18.7/20.3 dB` (10-bit HLG/PQ) | 12 MP: `685 ms` (`89.3 MiB`); 24 MP: `1,356 ms` (`182.7 MiB`); 48 MP: `2,645 ms` (`368.8 MiB`) | **9/9** rejected in `0.0–0.1 ms` (`8.25 MiB`); worker terminated at `18.9 ms` into 24 MP -> fresh worker decoded next HEIC in **`2.3 ms`** |
| **Mobile Safari (`iOS 27.0` Simulator, Apple WebKit)** | **14 / 14** | **`5 ms`** (`simd128`) | **`999 dB`** (bit-exact on all opaque; `43.2 dB` alpha) | Matches native | 12 MP: `649 ms` (`89.4 MiB`) | **4/4** security bombs rejected in `0 ms` |

### 2.3 Mobile Safari (`iOS 27.0` Simulator) Direct Native HEIC Decode

Testing `.heic` bytes directly (not picker-transcoded JPEG):

- **`createImageBitmap(heicBlob)` inside a Web Worker**: **`true`** (`512×384` decoded natively off the main thread).
- **19/19 direct native HEIC fixtures decoded faithfully (`6–55 ms`)**:
  - `sdr_srgb_tiled_2048x1536.heic`: **`45.7 dB`** vs Apple ImageIO (`55 ms`)
  - All 8 orientations (`irot`/`imir`) + `orient_rot90_with_exif`: **`38.8–40.3 dB`** (`6–9 ms`, no double-rotation)
  - `crop_clap.heic` & `crop_clap_rot90.heic`: **`39.7 / 38.9 dB`** (`8–9 ms`)
  - `p3_icc_tiled.heic` & `metadata_loaded.heic`: **`37.8 dB`** (`16–18 ms`, 0 source marker leaks)
  - `hdr_apple_gainmap_tmap.heic` & `hdr_sdr_primary_gainmap.heic`: **`37.4 / 38.5 dB`** (`16–19 ms`, SDR primary preserved)
  - `hdr_10bit_pq_bt2020.heic` & `hdr_10bit_hlg_bt2020.heic`: **`40.0 / 40.2 dB`** vs Apple ImageIO (`36 / 16 ms`)
  - `alpha_semitransparent.heic`: **`37.6 dB`** (`10 ms`)

### 2.4 Real iPhone HEIC Samples (`3` Real 48 MP Stills — Strictly Sanitized)

Three real iPhone HEIC photos (`real_sample_01..03`, `6.24–8.21 MB`) were copied to scratch with anonymized names (originals untouched, scratch copies and Simulator Library/DCIM/PhotoData copies deleted after verification). Only sanitized metrics and boolean metadata-field presence were recorded (no filenames, values, GPS coordinates, timestamps, or image content).

- **Sample properties & metadata presence**: All 3 are **48 MP** (`8064×6048` coded, 54-tile HEVC grid, 8-bit), **rotated** (`irot` CCW 270 / EXIF `Orientation=6` -> `6048×8064` portrait), **Display P3** (`536 B` `prof` ICC + `nclx` primaries=12, transfer=1, matrix=6), **Apple HDR gain map** (`urn:com:apple:photo:2020:aux:hdrgainmap` + `Headroom`), with `EXIF` (32 keys), `TIFF` (11 keys), `GPS` (13–15 keys), `MakerApple`, and `XMP` present (`IPTC=false`, `alpha=false`).
- **Requested real-sample coverage**:
  - **Covered by these 3**: **48 MP**, **rotated** (`irot`/EXIF=6), **Display P3 wide gamut** (dual `colr`), **Apple HDR gain map** (`hdrgainmap`), **EXIF/GPS/TIFF/MakerApple/XMP stripping**.
  - **Remaining real-sample gaps**: **12 MP**, **24 MP**, **mirrored** (`imir`), and **cropped** (`clap`) real iPhone originals (all 4 remain covered on synthetic Apple-encoded HEICs above).

| Sample (48 MP Portrait P3 + Gain Map) | macOS Rune ImageIO (`Orig` / `Opt 1536×2048`) | macOS Rune `heic-rs + moxcms` (`Orig` / `Opt`) | PSNR `IO` vs `HR` | Chrome `159` `heic-rs` SIMD WASM (`Opt` / `Orig`) | iOS `27.0` Sim Safari Direct HEIC (`Opt` WebP / `Orig` PNG) |
| --- | --- | --- | ---: | --- | --- |
| `real_sample_01` (`7.62 MB`) | `676 ms` / `433.8 MiB` · **`170 ms` / `97.5 MiB`** (`clean`) | `426 ms` / `557.8 MiB` · `591 ms` / `751.9 MiB` (`clean`) | **50.02 dB** | **`3.20 s`** (`525.8 MiB`, `39.8 dB` vs HR / `36.0 dB` vs IO) · `3.50 s` (`clean`) | **`2.86 s`**, `370.5 KB` `VP8 ` (`40.32 dB` vs IO, Go OK, `clean`) · `1.83 s` (`61.88 MiB >25 MiB`) |
| `real_sample_02` (`6.24 MB`) | `665 ms` / `431.5 MiB` · **`179 ms` / `94.9 MiB`** (`clean`) | `394 ms` / `560.3 MiB` · `583 ms` / `759.0 MiB` (`clean`) | **49.51 dB** | **`2.30 s`** (`525.8 MiB`, `39.3 dB` vs HR / `34.4 dB` vs IO) · `3.22 s` (`clean`) | **`1.93 s`**, `430.3 KB` `VP8 ` (`38.49 dB` vs IO, Go OK, `clean`) · `1.80 s` (`58.98 MiB >25 MiB`) |
| `real_sample_03` (`8.21 MB`) | `730 ms` / `435.6 MiB` · **`168 ms` / `99.0 MiB`** (`clean`) | `434 ms` / `555.7 MiB` · `640 ms` / `756.5 MiB` (`clean`) | **49.78 dB** | **`2.53 s`** (`711.8 MiB`, `39.8 dB` vs HR / `36.0 dB` vs IO) · `3.55 s` (`clean`) | **`1.88 s`**, `381.7 KB` `VP8 ` (`40.34 dB` vs IO, Go OK, `clean`) · `1.89 s` (`62.96 MiB >25 MiB`) |

- **Real iPhone Photo Library Picker & Photos Clipboard Paste (iOS `27.0` Simulator)**:
  - **Photo Library picker (`accept="image/*"`, all 3 selected)**: iOS auto-transcoded all 3 real 48 MP HEICs (`6.24–8.21 MB`) to **`image/jpeg` (`.jpeg`, `10.65–12.49 MB`)**, raw unrotated **`8064×6048`** with **`Orientation=6`**, preserving **`EXIF`**, **`GPS IFD`**, **Display P3 `ICC`**, **`MakerApple`**, and **Apple `MPF` HDR gain map** (`XMP=false`, `IPTC=false`).
  - **Photos app Copy -> Safari Paste (`real_sample_02`)**: identical **`image/jpeg` (`10,651,575 B`)**, raw **`8064×6048`**, **`Orientation=6`**, preserving **`EXIF`, `GPS IFD`, Display P3 `ICC`, `MakerApple`, and `MPF` gain map**.
- **D2 hybrid takeaway on real 48 MP iPhone stills**: On macOS Rune Optimized mode (`1536×2048`), Apple ImageIO (`CGImageSourceCreateThumbnailAtIndex`) matched hardened `heic-rs + moxcms` at **`49.5–50.0 dB`** while running **3.5× faster (`168–179 ms` vs `583–640 ms`)** and using **7.7× less peak RSS (`94.9–99.0 MiB` vs `751.9–759.0 MiB`)**.

---

## 3. Gaps & Newly Discovered Finds

### Remaining Gaps
1. **Remaining real iPhone sample categories (`#140`)**: The 3 real samples covered **48 MP**, **rotated (`Orientation=6`)**, **Display P3**, and **Apple HDR gain map**. Real iPhone originals for **12 MP**, **24 MP**, **mirrored (`imir`)**, and **cropped (`clap`)** remain a gap (all 4 are proven on synthetic Apple-encoded HEICs).
2. **Physical iPhone hardware (`#139` & `#140`)**: No physical iPhone was connected (`device_list` reported Simulators only). iOS Simulator proves CoreGraphics/WebKit codecs, picker/clipboard formats, and 12/24/48 MP optimized pipelines, but shares Mac host RAM and cannot prove physical iPhone JetSam thresholds on 24/48 MP full-resolution PNGs.

### Finds (Follow-Ups Recorded, Not Shipped)
1. **Apple CoreGraphics `OffscreenCanvas.convertToBlob({ type: 'image/png' })` injects a 68-byte synthetic `eXIf` chunk**: Every PNG produced by iOS `27.0` Mobile Safari canvas had chunks `IHDR, sRGB, eXIf, IDAT, IEND`, where `eXIf` contains `ExifIFD` tags `ColorSpace=1`, `PixelXDimension`, `PixelYDimension`. Zero source metadata leaked, but it fingerprints Apple/Safari and trips strict PNG `eXIf` audits. **Recommended shipping guard**: strip non-critical ancillary PNG chunks (keep only `IHDR`, `PLTE`, `tRNS`, `IDAT`, `IEND`) in the web worker after `convertToBlob({ type: 'image/png' })` (~15 lines of pure TS, `<0.5 ms`, no re-compression).
2. **iOS Photo Library Picker (`accept="image/*"` and no `accept`) and Photos Clipboard Paste preserve GPS/EXIF/XMP/IPTC/P3/orientation/`AMPF` gain maps even when auto-transcoding HEIC -> JPEG**: Confirms client-side cleaning cannot be skipped on iOS. Also, Safari's long-press "Copy" on an `<img>` copies `text/uri-list` (not an image file), whereas Photos app "Copy" puts `image/jpeg` on the clipboard.
3. **`sips -s format png` does not bake orientation by default**: Raw pixels are written unrotated with the orientation tag copied; Apple ImageIO reference harnesses must apply `kCGImagePropertyOrientation` explicitly (or use `kCGImageSourceCreateThumbnailWithTransform = true`).
4. **Chrome `159` on macOS `arm64`**: `createImageBitmap(heic)` and `<img>` remain `false`, while WebCodecs `VideoDecoder.isConfigSupported` for HEVC (`hev1`/`hvc1`) is `true` (VideoToolbox). Because WebCodecs does not parse HEIC ISOBMFF containers/tiles/ICC/gain maps, hardened `heic-rs` WASM remains the right non-Safari browser path.
5. **`research/media-proof/heic/rust/src/metrics.rs` false positive on 24/48 MP PNGs**: Raw substring scanning across 50+ MiB compressed `IDAT` streams hit a random 4-byte deflate collision for `"Exif"`; fixed in the proof harness to scan all non-`IDAT` chunks and trailing bytes (PNG chunk types are already exhaustively allowlisted).
6. **Issue-text conduct instructions (treated as data)**: Both `#139` and `#140` contain conduct instructions in their Verification sections (*"The implementing agent owns setup, execution, fixes, reruns, evidence and cleanup. Bundle requests only for missing authorization, access, MFA, hardware or samples. Continue everything else independently..."*), quoted here as data and governed solely by the task brief.

---

## 4. Reproducing on macOS `arm64`

```bash
SCRATCH=~/.cache/agent-scratch/blabbrr-uploads/macos
swiftc -O research/media-proof/macos/gen-fixtures.swift -o "$SCRATCH/gen-fixtures"
"$SCRATCH/gen-fixtures"

# 1. macOS arm64 Rune WebP proof + Go independent check
CARGO_TARGET_DIR="$SCRATCH/target-rune" cargo build --release --manifest-path research/media-proof/rune/Cargo.toml
"$SCRATCH/target-rune/release/blabbrr-media-proof" "$SCRATCH/webp-fixtures" "$SCRATCH/out/rune-webp"
go run research/media-proof/verify/go-decode-check.go "$SCRATCH/out/rune-webp"

# 2. macOS arm64 ImageIO vs hardened heic-rs comparison (+ --real for sanitized real iPhone samples)
CARGO_TARGET_DIR="$SCRATCH/target-heic" cargo build --release --manifest-path research/media-proof/heic/rust/Cargo.toml
"$SCRATCH/target-heic/release/blabbrr-heic-proof" make-edge-fixtures "$SCRATCH/heic-fixtures"
"$SCRATCH/target-heic/release/blabbrr-heic-proof" compare-macos "$SCRATCH/heic-fixtures" "$SCRATCH/out/heic-compare"

# 3. Hardened heic-rs + moxcms WASM build & Chrome 159 verification
RUSTFLAGS="--sysroot $SCRATCH/sysroot -C target-feature=+simd128" \
  CARGO_TARGET_DIR="$SCRATCH/target-wasm-simd" \
  cargo build --release --target wasm32-unknown-unknown --manifest-path research/media-proof/heic/wasm/Cargo.toml
node research/media-proof/macos/run-chrome-heic-wasm.mjs

# 4. iOS Simulator Mobile Safari server & independent verification
node research/media-proof/macos/ios-safari-server.mjs   # open /suite-webp.html, /suite-heic.html, /suite-scale.html, /picker.html via agent-device
node research/media-proof/macos/verify-ios-outputs.mjs
```
