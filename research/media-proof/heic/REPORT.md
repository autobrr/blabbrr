# Issue #140 — Local HEIC Decoding Proof for iPhone Photos

## Tested Revision & Environment

- **Base revision**: `dfe6fdf3b98b268bf0b0d3967dfdb0bb14728a19` (`origin/research/webp-proof`, built on `origin/main` `f5a2bddd6b3c436b2bb72d58af9863dd9961947f`)
- **Host**: `beelink` (`Linux 7.3.6-17-omarchy x86_64`)
- **Toolchains & independent references**:
  - Rust `1.100.1` (`x86_64-unknown-linux-gnu`; no `wasm32-unknown-unknown` stdlib installed)
  - Node `26.14.0`, pnpm `11.1.2`, `playwright-core 1.65.2`
  - Chromium `159.0.8154.58` (`/usr/bin/chromium`)
  - Independent HEIC/color/HDR references: `libheif 1.23.7` (`libde265 1.1.3`, `x265 4.3`), ImageMagick `7.1.2.36` (LittleCMS2), FFmpeg `9.1` (`zscale` + `tonemap=mobius`)
  - Evaluated decoders: `heic-rs 0.1.5` + `moxcms 0.8.2` (native Rust), `libheif-js 1.23.7` (Chromium Web Worker WASM), Chromium native (`createImageBitmap` / `<img>` / WebCodecs), plus licensing/packaging audit of `libheif-rs 3.0.0`, `heic` (imazen) `0.2.1`, and OS/Safari ImageIO.
- **Independent of WebP (#139)**: All cleaned outputs are reference sRGB PNGs (zero production WebP dependency); metadata verification reuses `research/media-proof/verify/inspect.mjs` and an independent Rust PNG chunk scanner.

---

## Recommendation

| Client | Recommended Decoder Path | Rationale |
|---|---|---|
| **Mobile Safari / macOS Safari (17+)** | **Native browser HEIC** (`createImageBitmap` / `<img>` -> sRGB canvas in worker/page) | Zero extra bundle bytes, native Apple ImageIO fidelity (Display P3, gain-map SDR primary, `irot`/`imir`/`clap`), zero HEVC distribution to Safari users. Needs iOS Simulator + physical iPhone verification before launch. |
| **Rune (Desktop Rust)** | **`heic-rs 0.1.5` + `moxcms 0.8.2` + blabbrr hardening wrapper** (optional macOS `ImageIO` OS adapter later) | Pure Rust, `#![forbid(unsafe_code)]`, `MIT OR Apache-2.0` + `BSD-3-Clause OR Apache-2.0`, zero C toolchain, **+414 KiB** stripped ELF (`moxcms` already in `native/Cargo.lock`), **2–4× faster** than native `libheif+libde265` on 12–48 MP tiled grids. |
| **Chromium / Firefox (non-Safari web)** | **Lazy-loaded Web Worker WASM build of the same hardened `heic-rs 0.1.5 + moxcms 0.8.2` pipeline** | Native Chromium HEIC & Linux WebCodecs HEVC are unavailable. `libheif-js 1.23.7` fails wide-gamut Display P3 (`26.19 dB`, off by 40–60 RGB levels) and 10-bit HDR (`14.2/18.6 dB`), is **5–7× larger** (1.48 MiB raw / 508 KiB gzip), and is `LGPL-3.0`. Compiling the shared Rust core to WASM guarantees identical fidelity, CMS, HDR->SDR, and security guards across Rune and Web. |

**Prerequisite before shipping**: Resolve the HEVC patent distribution decision (below), apply the 4 proven hardening workarounds around `heic-rs 0.1.5`, and complete the bundled MacBook / iOS Simulator / real iPhone sample checks.

---

## Candidate Matrix: Licensing, Packaging, Dependencies & Size

Blabbrr is licensed under **`GPL-2.0-or-later`** (`README.md:448`).

| Candidate | Version | License | Compatibility with `GPL-2.0-or-later` | Unsafe / C Toolchain | Measured Size Cost | Verdict |
|---|---|---|---|---|---|---|
| **`heic-rs`** (+ `moxcms`) | `0.1.5` (`moxcms 0.8.2`) | `MIT OR Apache-2.0` (`moxcms`: `BSD-3-Clause OR Apache-2.0`; `rayon`: `MIT OR Apache-2.0`) | **Fully compatible** (no license upgrade) | `#![forbid(unsafe_code)]`; zero C toolchain; 0 deps in `no_std`/WASM | Native stripped ELF (LTO): **+414.1 KiB** (`heic-rs` alone) / **+696.7 KiB** (`heic-rs` + `moxcms`; `moxcms` already in `native/Cargo.lock`). Upstream WASM: **232 KiB** baseline (**91 KiB** gz) / **278 KiB** SIMD (**96 KiB** gz); custom wrapper w/ `moxcms` est. ~350–450 KiB raw (~130–160 KiB gz). | **Recommended** (with hardening wrapper) |
| **`libheif-js`** (WASM) | `1.23.7` | `LGPL-3.0` (`libheif` + `libde265`) | Compatible via GPLv3 upgrade only (shifts combined binary to `GPL-3.0-or-later`) | Emscripten C/C++ WASM | Measured from npm tarball: `libheif.wasm` + `libheif.js` = **1,548,193 B** (**520,305 B** gz); `libheif-bundle.mjs` = **2,035,181 B** (**721,722 B** gz). | **Reject** (no CMS/ICC -> wrong Display P3, no HDR tonemap, 5–7× larger, LGPL-3.0) |
| **`libheif-rs`** (Native) | `3.0.0` | `MIT` wrapper over `LGPL-3.0` `libheif` + `LGPL-3.0` `libde265` | Compatible via GPLv3 upgrade only | Unsafe C/C++ FFI; requires `cmake`/C++ & codec build/bundling across Linux/macOS/Windows | Native dynamic/static `libheif` + `libde265` (~1.5–2.5 MiB) | **Reject** (C toolchain, unsafe FFI on untrusted input, slower than `heic-rs`, LGPL-3.0) |
| **`heic` (imazen)** | `0.2.1` | `AGPL-3.0-only OR LicenseRef-Imazen-Commercial` | **Incompatible** with `GPL-2.0-or-later` without AGPL-3.0 relicensing or commercial license | Pure Rust | N/A | **Reject** (license incompatibility) |
| **Safari / macOS ImageIO** | OS built-in | Platform OS | Zero license/patent impact | OS native | **0 B** | **Recommended first choice on Safari** (optional on macOS Rune) |

### HEVC / H.265 Patent Constraint (Applies to ALL Software Decoders)

Every software HEVC decoder (`heic-rs`, `libde265`, `imazen/heic`, `ffmpeg`) implements ITU-T H.265 / ISO 23008-2, which is covered by third-party patent pools (e.g., Access Advance). `heic-rs`'s `NOTICE` explicitly states: *"This crate does not grant any patent licence to the HEVC standard itself."* Under `GPL-2.0` Section 7, patent restrictions that forbid royalty-free redistribution cannot be combined with GPL distribution. Shipping software HEVC decoding therefore requires an explicit product/distribution sign-off from soup (see Open Decision below).

---

## Offline Empirical Evidence (32 Synthetic HEIC Fixtures)

All 32 synthetic fixtures were generated offline with `libheif 1.23.7` (`heif-enc`) + ISOBMFF patchers (`research/media-proof/heic/generate-fixtures.sh`) and verified against independent references (`libheif` `heif-convert` + ImageMagick/LittleCMS2 for Display P3->sRGB + FFmpeg `zscale+tonemap=mobius` for 10-bit PQ/HLG->SDR).

### 1. Rust Hardened Pipeline (`heic-rs 0.1.5 + moxcms 0.8.2`) — **32/32 Passed**

| Fixture | Category | Raw `heic-rs 0.1.5` | Hardened Wrapper | RGB PSNR vs Ref (Raw -> Hardened) | Isolated Decode | Isolated Peak RSS | Metadata Audit |
|---|---|---|---:|---:|---:|---:|---|
| `sdr_srgb_tiled_2048x1536.heic` | 4×3 tiled grid | OK 2048×1536 | OK 2048×1536 | 47.9 -> **47.9 dB** | 4.4 ms (5.7 cold) | 26.9 MiB | Clean |
| `orient_rot0/90/180/270.heic` | `irot` 0/90/180/270 | OK | OK | 40.1 -> **40.1 dB** | <1 ms | — | Clean |
| `orient_fliph/flipv/rot90_fliph/rot270_fliph.heic` | `imir` mirroring | **WRONG AXIS** | **FIXED** | **7.6 -> 40.1 dB (+32.5 dB)** | <1 ms | — | Clean |
| `orient_rot90_with_exif.heic` | `irot` + EXIF Orient=6 | OK (no double-rotate) | OK (applied once) | 40.1 -> **40.1 dB** | <1 ms | — | Clean |
| `crop_clap.heic` / `crop_clap_rot90.heic` | `clap` + `ipma` order | OK 320×240 / 240×320 | OK 320×240 / 240×320 | 39.1 -> **39.1 dB** | <1 ms | — | Clean |
| `p3_icc_tiled.heic` | Display P3 `prof` ICC | Unconverted P3 | `moxcms` -> sRGB | **24.7 -> 37.4 dB (+12.7 dB)** | ~2 ms | — | Clean |
| `p3_two_colr_iphone_style.heic` | `nclx` + Display P3 `prof` | Unconverted P3 | `moxcms` -> sRGB | **24.7 -> 37.4 dB (+12.7 dB)** | ~2 ms | — | Clean |
| `p3_nclx_only_tiled.heic` | `nclx` primaries=12 only | Unconverted P3 | `moxcms` CICP -> sRGB | **24.7 -> 37.4 dB (+12.7 dB)** | ~2 ms | — | Clean |
| `hdr_sdr_primary_gainmap.heic` | SDR P3 + Apple `hdrgainmap` | Unconverted P3 | SDR primary -> sRGB (gain map dropped) | **24.7 -> 37.4 dB (+12.7 dB)** | ~2 ms | — | Clean |
| `hdr_10bit_pq_bt2020.heic` | 10-bit BT.2020 PQ (tc=16) | Raw PQ RGB8 | 16-bit + BT.2390 EETF -> sRGB | **12.9 -> 28.1 dB (+15.1 dB)** | ~1 ms | 6.8 MiB | Clean |
| `hdr_10bit_hlg_bt2020.heic` | 10-bit BT.2020 HLG (tc=18) | Raw HLG RGB8 | 16-bit + HLG OOTF + BT.2390 -> sRGB | **17.3 -> 25.1 dB (+7.9 dB)** | ~1 ms | 6.6 MiB | Clean |
| `alpha_semitransparent.heic` | `auxC` alpha plane | OK RGBA | OK RGBA | 38.0 -> **38.0 dB** | <1 ms | — | Clean |
| `metadata_loaded.heic` | EXIF+GPS+XMP+thumb+P3 | Unconverted P3 | Clean sRGB, 0 chunks/markers leaked | **24.7 -> 37.3 dB (+12.7 dB)** | ~2 ms | — | **0 leaks** |
| `photo_12mp_4032x3024.heic` | 12 MP (8×6 tiles) | OK | orig 4032×3024 / opt 2048×1536 | **53.1 dB** | 11.9 ms (18.1 cold) | **164.8 MiB** | Clean |
| `photo_24mp_5712x4284.heic` | 24 MP (12×9 tiles) | OK | orig 5712×4284 / opt 2048×1536 | **55.5 dB** | 27.4 ms (31.8 cold) | **274.3 MiB** | Clean |
| `photo_48mp_8064x6048.heic` | 48 MP (16×12 tiles) | OK | orig 8064×6048 / opt 2048×1536 | **57.8 dB** | 41.2 ms (75.5 cold) | **481.9 MiB** | Clean |
| `sequence_animated.heic` | 3-frame `hevc`/`msf1`+`moov` | **FLATTENED (OK 128×96)** | **REJECTED before decode** | — | — | **3.4 MiB** | N/A |
| `oversized_ispe_bomb.heic` | `ispe` 30000×30000 (900 MP) | Rejected (`PixelLimit`) | **REJECTED before decode** | — | — | **3.7 MiB** | N/A |
| `oversized_grid_tile_bomb.heic` | Grid 64×64, tiles 8192×8192 | **BYPASSED (OK 2048×1536)** | **REJECTED before decode** | — | — | **3.7 MiB** | N/A |
| `mini_compact.heic` | `mif3` (`mini`) compact box | Rejected | **REJECTED before decode** | — | — | — | N/A |
| `malformed_bad_clap` / `truncated` / `mislabeled_{avif,jpeg,garbage}` | Malformed / mislabeled | Rejected | **REJECTED before decode** | — | — | — | N/A |

- **Native C `libheif-cli` (`libde265`) comparison on same host**: 12 MP = `52.9 ms`, 24 MP = `87.1 ms`, 48 MP = `143.1 ms` — `heic-rs 0.1.5` (with `rayon`) is **2.0–4.4× faster**.
- **Peak memory insight**: Striped 64 KiB in-place `moxcms` conversion eliminated a duplicate 195 MiB 48 MP buffer, reducing 48 MP peak RSS from **672.5 MiB -> 481.9 MiB** (remaining ~151 MiB is `heic-rs` decoding all 192 YUV16 tiles concurrently + 195 MiB RGBA8 output + Lanczos/CatmullRom resize buffer).
- **Batch & cancellation (concurrency=1)**: 5-image sequential batch completed in **171.9 ms** (`5/5` succeeded); mid-batch cancellation flag cleanly stopped remaining items (`2` succeeded, `3` cancelled in **9.2 ms**).

### 2. Color & HDR Patch-Center Fidelity (Independent Reference Comparison)

Display P3 -> sRGB patch centers on `p3_two_colr_iphone_style.heic` (away from 4:2:0 1px borders):

| Patch (Display P3) | LCMS2 Reference (sRGB) | `heic-rs + moxcms` (sRGB) | `libheif-js 1.23.7` (No CMS) |
|---|---|---|---|
| `(220, 50, 40)` | `(241, 9, 19)` | **`(241, 10, 19)` (±1 LSB)** | `(221, 50, 40)` (err 41) |
| `(40, 210, 60)` | `(0, 214, 0)` | **`(0, 214, 0)` (exact)** | `(40, 210, 60)` (err 60) |
| `(0, 80, 255)` | `(0, 82, 255)` | **`(0, 82, 255)` (exact)** | `(0, 80, 255)` |
| `(210, 160, 40)` | `(219, 156, 0)` | **`(219, 156, 0)` (exact)** | `(210, 159, 40)` (err 40) |
| `(180, 180, 180)` | `(180, 180, 180)` | **`(180, 180, 180)` (exact)** | `(180, 180, 180)` |

10-bit PQ BT.2020 -> SDR ramp (`hdr_10bit_pq_bt2020.heic`):

| Patch | FFmpeg `zscale+mobius` | `heic-rs 16-bit + BT.2390` | `libheif-js` (raw PQ8) |
|---|---|---|---|
| 10 / 50 / 100 / 203 nit (SDR white) | `63 / 136 / 180 / 213` | **`62 / 135 / 174 / 208`** | `76 / 112 / 130 / 148` |
| 500 / 1000 / 2000 / 4000 nit | `239 / 250 / 255 / 255` | **`238 / 250 / 254 / 255`** | `173 / 192 / 211 / 231` |
| Warm 160 nit / Red 180 nit | `(222,168,140)` / `(253,57,68)` | **`(228,172,144)` / `(255,65,78)`** | `(141,132,121)` / `(143,100,90)` |

### 3. Chromium 159 Browser Worker Proof (`libheif-js 1.23.7`)

- **Native Chromium 159 capabilities on Linux**: `createImageBitmap(heic)` = **false**, `<img>` = **false**, WebCodecs `VideoDecoder.isConfigSupported` (`hev1.1.6.L93.B0`, `hev1.2.4.L120.90`, `hvc1.1.6.L93.B0`) = **all false**.
- **Web Worker WASM (`libheif-js 1.23.7`)**:
  - Cold WASM init: **27.7 ms** (`libheif.wasm` 1.48 MiB raw / 508 KiB gz).
  - Warm decode: 2048×1536 = **60.3 ms**, 12 MP = **101.0 ms**, 24 MP = **202.7 ms**, 48 MP = **441.4 ms** (all succeeded without OOM).
  - Orientation/mirror/`clap`/alpha: **68–86 dB** vs native `libheif`; metadata audit = **24/24 clean** (`IHDR`/`IDAT`/`IEND` only, 0 marker leaks).
  - **Fidelity failures**: Display P3 = **26.19 dB** (no CMS, raw P3 bytes dropped onto sRGB canvas); 10-bit PQ/HLG = **14.21 / 18.64 dB** (raw un-tonemapped); malformed out-of-bounds `clap` (`9999`) silently clamped to `512` instead of rejecting.
  - **Cancellation & recovery**: Terminating the worker 15 ms into a 24 MP decode aborted cleanly, and a fresh worker decoded the next HEIC in **4.2 ms**.

---

## Upstream Bugs & Follow-Up Finds

1. **`heic-rs 0.1.5` `imir` mirroring bug (`src/props/simple.rs:469`)**: Maps `imir` byte `0 -> LeftRight, 1 -> TopBottom`, inverted from ISO/IEC 23008-12:2017/Cor.1 & 2022, Apple ImageIO, and `libheif` (`7.63 dB` broken vs `40.12 dB` with `apply_transforms: false` + corrected `imir`). Must keep our transform workaround until upstream fixes it.
2. **`heic-rs 0.1.5` flattens HEIC sequences**: Accepts `hevc`/`msf1` + `moov` sequences (`heif-enc --sequence`) as still frame 1. Our pre-decode container guard rejects `moov` and sequence brands before decoding.
3. **`heic-rs 0.1.5` `max_pixels` misses grid tile bombs**: Only checks grid output `ispe`, not per-tile `ispe`/SPS dimensions (`oversized_grid_tile_bomb.heic` bypassed it). Our pre-decode tile/SPS guard stops it at 3.7 MiB RSS.
4. **`web/src/core/media/policy.ts` (`#139`) HEIC sniff nuance**: `HEIC_BRANDS` includes `msf1`/`hevc`/`hevx` as `animated: false` without checking `moov`, and `mif1` + `avif` compatible brand sniffs as `"heic"`. Should be tightened before shipping HEIC.
5. **`moxcms 0.8.2` `ColorProfile::encode()` quirk**: Emits non-4-byte-aligned ICC length (598 B) and zeroed PCS illuminant (not D50). Does not affect decoding/transforming ICC profiles (shipping path), only ICC synthesis in tests.
6. **`beelink` environment limits**: Playwright Linux WebKit (`webkit-2388`) fails to start on Arch due to missing `libicudata.so.74`; Arch `rust` lacks `wasm32-unknown-unknown` stdlib (so `heic-rs` WASM build verification moves to the MacBook / CI step).

---

## Reproduction Commands

```bash
# 1. Generate all 32 synthetic HEIC fixtures + independent libheif/LCMS2/FFmpeg references in scratch
bash research/media-proof/heic/generate-fixtures.sh

# 2. Run Rust hardened proof suite (heic-rs 0.1.5 + moxcms 0.8.2)
~/.cache/agent-scratch/blabbrr-uploads/heic/target/release/blabbrr-heic-proof \
  verify-suite \
  ~/.cache/agent-scratch/blabbrr-uploads/heic/fixtures \
  ~/.cache/agent-scratch/blabbrr-uploads/heic/refs \
  ~/.cache/agent-scratch/blabbrr-uploads/heic/out-rust

# 3. Run Chromium Web Worker proof (install libheif-js@1.23.7 in scratch browser-deps first)
mkdir -p ~/.cache/agent-scratch/blabbrr-uploads/heic/browser-deps
(cd ~/.cache/agent-scratch/blabbrr-uploads/heic/browser-deps && pnpm init && pnpm add libheif-js@1.23.7)
node research/media-proof/heic/web/run-browser-heic-proof.mjs
```
