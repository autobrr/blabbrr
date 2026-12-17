use crate::isobmff;
use heic_rs::props::colr::Nclx;
use heic_rs::props::simple::Mirror;
use heic_rs::context::Context;
use heic_rs::{DecodeOptions, PixelLayout, Transform};
use image::imageops::FilterType;
use image::{RgbaImage, imageops};
use moxcms::{
    CicpColorPrimaries, CicpProfile, ColorProfile, Layout, MatrixCoefficients as MoxMatrix,
    RenderingIntent, TransferCharacteristics, TransformOptions,
};
use serde::Serialize;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Instant;

pub const DEFAULT_MAX_INPUT_BYTES: usize = 50 * 1024 * 1024; // 50 MiB (matches core/media/policy.ts)
pub const DEFAULT_MAX_DIM: u32 = 16_384;
pub const DEFAULT_MAX_PIXELS: u64 = 50_000_000; // Covers 48 MP iPhone (8064x6048 = 48.77 MP)
pub const DEFAULT_MAX_GRID_PIXELS: u64 = 75_000_000; // Allows normal 512px edge overhang on 48 MP (16x12x512x512 = 50.33 MP)
pub const DEFAULT_MAX_TILES: u64 = 512;

#[derive(Debug, Clone, Copy, Serialize)]
pub struct PrepPolicy {
    pub max_input_bytes: usize,
    pub max_width: u32,
    pub max_height: u32,
    pub max_pixels: u64,
    pub max_grid_pixels: u64,
    pub max_tiles: u64,
    pub optimized_max_dim: u32,
}

impl Default for PrepPolicy {
    fn default() -> Self {
        Self {
            max_input_bytes: DEFAULT_MAX_INPUT_BYTES,
            max_width: DEFAULT_MAX_DIM,
            max_height: DEFAULT_MAX_DIM,
            max_pixels: DEFAULT_MAX_PIXELS,
            max_grid_pixels: DEFAULT_MAX_GRID_PIXELS,
            max_tiles: DEFAULT_MAX_TILES,
            optimized_max_dim: 2048,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
pub enum CleanMode {
    Optimized,
    OriginalResolution,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
pub enum ColorPath {
    SrgbDirect,
    IccToSrgb,
    CicpWideGamutToSrgb,
    HdrPqToneMapToSrgb,
    HdrHlgToneMapToSrgb,
    UnsupportedColor,
}

#[derive(Debug, Clone, Serialize)]
pub struct NclxSummary {
    pub primaries: u16,
    pub transfer: u16,
    pub matrix_code: u16,
    pub full_range: bool,
}

#[derive(Debug, Clone, Serialize)]
pub struct ProbeReport {
    pub input_bytes: usize,
    pub major_brand: String,
    pub compat_brands: Vec<String>,
    pub has_moov: bool,
    pub is_mini: bool,
    pub is_sequence: bool,
    pub coded_dims: (u32, u32),
    pub displayed_dims: (u32, u32),
    pub bit_depth: u8,
    pub is_grid: bool,
    pub grid_tiles: u64,
    pub total_tile_pixels: u64,
    pub has_alpha: bool,
    pub has_gain_map: bool,
    pub gain_map_urn: Option<String>,
    pub has_exif: bool,
    pub has_xmp: bool,
    pub has_icc: bool,
    pub icc_bytes: usize,
    pub nclx: Option<NclxSummary>,
    pub color_path: ColorPath,
    pub transforms: Vec<String>,
    pub unknown_essential: bool,
}

#[derive(Debug, Clone, Serialize)]
pub struct PrepOutput {
    pub probe: ProbeReport,
    pub output_dims: (u32, u32),
    pub mode: CleanMode,
    pub decode_ms: f64,
    pub total_ms: f64,
    pub used_hdr_sdr_primary_only: bool,
    pub used_hdr_tonemap: bool,
    pub imir_workaround_applied: bool,
}

fn fourcc_str(b: &[u8; 4]) -> String {
    String::from_utf8_lossy(b).to_string()
}

fn classify_color(has_icc: bool, nclx: Option<Nclx>) -> ColorPath {
    if let Some(n) = nclx {
        if n.transfer == 16 {
            return ColorPath::HdrPqToneMapToSrgb;
        }
        if n.transfer == 18 {
            return ColorPath::HdrHlgToneMapToSrgb;
        }
    }
    if has_icc {
        return ColorPath::IccToSrgb;
    }
    if let Some(n) = nclx {
        let supported_sdr_transfer = matches!(n.transfer, 1 | 2 | 4 | 5 | 6 | 13);
        if !supported_sdr_transfer {
            return ColorPath::UnsupportedColor;
        }
        if matches!(n.primaries, 9 | 11 | 12) {
            return ColorPath::CicpWideGamutToSrgb;
        }
    }
    ColorPath::SrgbDirect
}

/// Inspect container headers, enforce all security & resource bounds, and reject
/// sequences, `mini`, AVIF, oversized dimensions, grid tile bombs, and unsupported color
/// BEFORE decoding a single pixel.
pub fn probe_and_guard(bytes: &[u8], policy: &PrepPolicy) -> Result<ProbeReport, String> {
    if bytes.is_empty() {
        return Err("empty input".into());
    }
    if bytes.len() > policy.max_input_bytes {
        return Err(format!(
            "input exceeds max_input_bytes ({} > {})",
            bytes.len(),
            policy.max_input_bytes
        ));
    }

    // Top-level box inspection catches `moov` sequences and `mif3` (`mini`) before heic-rs.
    let top = isobmff::top_level_boxes(bytes)?;
    let has_moov = top.iter().any(|(k, _, _)| k == b"moov");
    let has_mini = top.iter().any(|(k, _, _)| k == b"mini");
    let (major, compat) = isobmff::read_ftyp_brands(bytes)?;

    let is_mini = has_mini || &major == b"mif3" || compat.iter().any(|c| c == b"mif3");
    if is_mini {
        return Err("unsupported compact HEIF (`mini` / `mif3`) container".into());
    }

    let is_avif = &major == b"avif"
        || &major == b"avis"
        || compat.iter().any(|c| c == b"avif" || c == b"avis");
    if is_avif {
        return Err("AVIF input rejected by HEIC decoder".into());
    }

    let seq_brand = matches!(&major, b"msf1" | b"hevc" | b"hevx")
        || compat.iter().any(|c| matches!(c, b"msf1" | b"hevc" | b"hevx"));
    let is_sequence = has_moov || seq_brand;
    if is_sequence {
        return Err(format!(
            "refusing HEIC image sequence without flattening (has_moov={has_moov}, major={}, compat={:?})",
            fourcc_str(&major),
            compat.iter().map(fourcc_str).collect::<Vec<_>>()
        ));
    }

    let ctx = Context::open(bytes).map_err(|e| format!("container open failed: {e}"))?;
    let primary = ctx.meta.primary;
    let p = ctx
        .props(primary)
        .map_err(|e| format!("primary props failed: {e}"))?;
    let unknown_essential = ctx.meta.props.unknown_essential(primary).is_some();

    let (cw, ch) = ctx
        .coded_size(primary, &p)
        .map_err(|e| format!("coded_size failed: {e}"))?;
    let (tw, th) = heic_rs::transform::transformed_size(cw, ch, &p.transforms)
        .map_err(|e| format!("transformed_size failed: {e}"))?;

    for (label, w, h) in [("coded", cw, ch), ("displayed", tw, th)] {
        if w == 0 || h == 0 {
            return Err(format!("{label} dimension is zero ({w}x{h})"));
        }
        if w > policy.max_width || h > policy.max_height {
            return Err(format!(
                "{label} dimension {w}x{h} exceeds max {}x{}",
                policy.max_width, policy.max_height
            ));
        }
        let px = u64::from(w) * u64::from(h);
        if px > policy.max_pixels {
            return Err(format!(
                "{label} pixel count {px} exceeds max_pixels {}",
                policy.max_pixels
            ));
        }
    }

    // Grid tile bomb guard: check tile count, every tile's `ispe` AND HEVC SPS size!
    let mut is_grid = false;
    let mut grid_tiles = 0u64;
    let mut total_tile_pixels = u64::from(cw) * u64::from(ch);
    if let Some((grid, tiles)) = ctx
        .grid(primary)
        .map_err(|e| format!("grid parse failed: {e}"))?
    {
        is_grid = true;
        grid_tiles = grid.tile_count();
        if grid_tiles > policy.max_tiles {
            return Err(format!(
                "grid tile count {grid_tiles} exceeds max_tiles {}",
                policy.max_tiles
            ));
        }
        let mut sum_px = 0u64;
        for &tile_id in &tiles {
            let tp = ctx
                .props(tile_id)
                .map_err(|e| format!("tile {tile_id} props failed: {e}"))?;
            let (tile_w, tile_h) = ctx
                .coded_size(tile_id, &tp)
                .map_err(|e| format!("tile {tile_id} coded_size failed: {e}"))?;
            if tile_w > policy.max_width || tile_h > policy.max_height {
                return Err(format!(
                    "tile {tile_id} ispe {tile_w}x{tile_h} exceeds max {}x{}",
                    policy.max_width, policy.max_height
                ));
            }
            // Also probe the actual HEVC SPS inside hvcC so a lying `ispe` cannot slip through.
            if let Some(hvcc) = tp.hvcc.as_ref() {
                let sps = heic_rs::hevc::probe(&hvcc.parameter_sets())
                    .map_err(|e| format!("tile {tile_id} SPS probe failed: {e}"))?;
                if sps.width > policy.max_width || sps.height > policy.max_height {
                    return Err(format!(
                        "tile {tile_id} SPS {}x{} exceeds max {}x{}",
                        sps.width, sps.height, policy.max_width, policy.max_height
                    ));
                }
                let sps_px = u64::from(sps.width) * u64::from(sps.height);
                let ispe_px = u64::from(tile_w) * u64::from(tile_h);
                sum_px = sum_px.saturating_add(sps_px.max(ispe_px));
            } else {
                sum_px = sum_px.saturating_add(u64::from(tile_w) * u64::from(tile_h));
            }
            if sum_px > policy.max_grid_pixels {
                return Err(format!(
                    "grid cumulative tile pixels {sum_px} exceeds max_grid_pixels {}",
                    policy.max_grid_pixels
                ));
            }
        }
        total_tile_pixels = sum_px;
    } else if let Some(hvcc) = p.hvcc.as_ref() {
        // Single coded item: also check SPS dimensions directly!
        let sps = heic_rs::hevc::probe(&hvcc.parameter_sets())
            .map_err(|e| format!("primary SPS probe failed: {e}"))?;
        let sps_px = u64::from(sps.width) * u64::from(sps.height);
        if sps.width > policy.max_width || sps.height > policy.max_height || sps_px > policy.max_pixels {
            return Err(format!(
                "primary SPS {}x{} ({sps_px} px) exceeds policy bounds",
                sps.width, sps.height
            ));
        }
    }

    // Check alpha auxiliary item bounds too.
    let alpha_item = ctx
        .alpha_item(primary)
        .map_err(|e| format!("alpha lookup failed: {e}"))?;
    if let Some(aid) = alpha_item {
        let ap = ctx.props(aid).map_err(|e| format!("alpha props: {e}"))?;
        let (aw, ah) = ctx
            .coded_size(aid, &ap)
            .map_err(|e| format!("alpha coded_size: {e}"))?;
        if u64::from(aw) * u64::from(ah) > policy.max_pixels {
            return Err(format!("alpha item {aw}x{ah} exceeds max_pixels"));
        }
    }

    // Detect Apple HDR gain map auxiliary items (`auxC`) or ISO 21496-1 `tmap`.
    let mut gain_map_urn: Option<String> = None;
    for r in &ctx.meta.refs {
        if r.kind == heic_rs::meta::iref::RefKind::Auxl && r.to.contains(&primary) {
            if let Ok(ap) = ctx.props(r.from) {
                if let Some(auxc) = ap.auxc {
                    if auxc.urn.contains("hdrgainmap") || auxc.urn.contains("gainmap") {
                        gain_map_urn = Some(auxc.urn.to_string());
                    }
                }
            }
        }
    }
    if gain_map_urn.is_none()
        && ctx.meta.items.iter().any(|i| &i.item_type == b"tmap")
    {
        gain_map_urn = Some("iso-21496-1:tmap".to_string());
    }

    // Resolve color metadata (`colr` ICC + `colr` nclx + HEVC VUI).
    let icc = ctx
        .declared_icc(primary)
        .map_err(|e| format!("declared_icc: {e}"))?;
    let declared_nclx = ctx
        .declared_nclx(primary)
        .map_err(|e| format!("declared_nclx: {e}"))?;
    let effective_nclx = if let Some(n) = declared_nclx {
        Some(n)
    } else {
        // Check VUI on primary or first tile.
        let coded_props = if let Some((_, tiles)) = ctx.grid(primary).ok().flatten() {
            tiles.first().and_then(|t| ctx.props(*t).ok())
        } else {
            Some(p.clone())
        };
        coded_props
            .and_then(|cp| cp.hvcc)
            .and_then(|hvcc| heic_rs::hevc::video_signal(&hvcc.parameter_sets()).ok().flatten())
            .map(Nclx::from)
    };

    let color_path = classify_color(icc.is_some(), effective_nclx);
    if color_path == ColorPath::UnsupportedColor {
        return Err(format!(
            "unsupported color profile/transfer in nclx ({effective_nclx:?}); refuse rather than misrender"
        ));
    }

    let info = heic_rs::probe(bytes).map_err(|e| format!("probe failed: {e}"))?;
    let transforms = p
        .transforms
        .iter()
        .map(|t| format!("{t:?}"))
        .collect::<Vec<_>>();

    Ok(ProbeReport {
        input_bytes: bytes.len(),
        major_brand: fourcc_str(&major),
        compat_brands: compat.iter().map(fourcc_str).collect(),
        has_moov,
        is_mini,
        is_sequence,
        coded_dims: (cw, ch),
        displayed_dims: (tw, th),
        bit_depth: info.bit_depth,
        is_grid,
        grid_tiles,
        total_tile_pixels,
        has_alpha: alpha_item.is_some(),
        has_gain_map: gain_map_urn.is_some(),
        gain_map_urn,
        has_exif: info.has_exif,
        has_xmp: info.has_xmp,
        has_icc: icc.is_some(),
        icc_bytes: icc.map_or(0, |b| b.len()),
        nclx: effective_nclx.map(|n| NclxSummary {
            primaries: n.primaries,
            transfer: n.transfer,
            matrix_code: n.matrix_code,
            full_range: n.range == heic_rs::Range::Full,
        }),
        color_path,
        transforms,
        unknown_essential,
    })
}

/// Apply `clap`, `irot`, `imir` in `ipma` order, optionally correcting heic-rs 0.1.5's
/// inverted `imir` axis (ISO/IEC 23008-12:2017/Cor.1 & 2022: axis=0 is TopBottom, axis=1 is LeftRight).
fn apply_transforms_fixed(
    mut img: heic_rs::Image,
    transforms: &[Transform],
) -> Result<(heic_rs::Image, bool), String> {
    let mut fixed_imir = false;
    for t in transforms {
        img = match *t {
            Transform::Crop(c) => {
                heic_rs::transform::crop(img, c).map_err(|e| format!("clap crop: {e}"))?
            }
            Transform::Rotate(r) => heic_rs::transform::rotate(img, r),
            Transform::Mirror(m) => {
                fixed_imir = true;
                // heic-rs 0.1.5 maps imir byte 0 -> LeftRight and 1 -> TopBottom,
                // which is inverted from ISO/IEC 23008-12:2022, Apple ImageIO, and libheif.
                let corrected = match m {
                    Mirror::LeftRight => Mirror::TopBottom,
                    Mirror::TopBottom => Mirror::LeftRight,
                };
                heic_rs::transform::mirror(img, corrected)
            }
        };
    }
    Ok((img, fixed_imir))
}

fn pq_eotf(e_prime: f32) -> f32 {
    const M1: f32 = 2610.0 / 16384.0;
    const M2: f32 = 2523.0 / 32.0;
    const C1: f32 = 3424.0 / 4096.0;
    const C2: f32 = 2413.0 / 128.0;
    const C3: f32 = 2392.0 / 128.0;
    let ep = e_prime.clamp(0.0, 1.0);
    let p = ep.powf(1.0 / M2);
    let num = (p - C1).max(0.0);
    let den = (C2 - C3 * p).max(1e-7);
    (num / den).powf(1.0 / M1)
}

fn pq_oetf(linear: f32) -> f32 {
    const M1: f32 = 2610.0 / 16384.0;
    const M2: f32 = 2523.0 / 32.0;
    const C1: f32 = 3424.0 / 4096.0;
    const C2: f32 = 2413.0 / 128.0;
    const C3: f32 = 2392.0 / 128.0;
    let y = linear.clamp(0.0, 1.0).powf(M1);
    ((C1 + C2 * y) / (1.0 + C3 * y)).powf(M2)
}

fn hlg_inv_oetf(ep: f32) -> f32 {
    const A: f32 = 0.17883277;
    const B: f32 = 0.28466892;
    const C: f32 = 0.55991073;
    let x = ep.clamp(0.0, 1.0);
    if x <= 0.5 {
        (x * x) / 3.0
    } else {
        (((x - C) / A).exp() + B) / 12.0
    }
}

fn srgb_oetf(linear: f32) -> u8 {
    let x = linear.clamp(0.0, 1.0);
    let s = if x <= 0.0031308 {
        12.92 * x
    } else {
        1.055 * x.powf(1.0 / 2.4) - 0.055
    };
    (s * 255.0 + 0.5).clamp(0.0, 255.0) as u8
}

/// ITU-R BT.2390 EETF in PQ domain, mapping `[0, l_master]` nits -> `[0, 203]` nits SDR.
fn bt2390_tonemap_nits(l_nits: f32, l_master: f32) -> f32 {
    if l_nits <= 0.0 {
        return 0.0;
    }
    let e_max = pq_oetf((l_master / 10000.0).clamp(0.0203, 1.0));
    let max_lum = pq_oetf(203.0 / 10000.0) / e_max;
    let e1 = (pq_oetf(l_nits / 10000.0) / e_max).clamp(0.0, 1.0);
    let ks = (1.5 * max_lum - 0.5).clamp(0.0, max_lum);
    let e2 = if e1 < ks || (1.0 - ks) <= 1e-6 {
        e1
    } else {
        let t = (e1 - ks) / (1.0 - ks);
        let t2 = t * t;
        let t3 = t2 * t;
        let h00 = 2.0 * t3 - 3.0 * t2 + 1.0;
        let h10 = t3 - 2.0 * t2 + t;
        let h01 = -2.0 * t3 + 3.0 * t2;
        h00 * ks + h10 * (1.0 - ks) + h01 * max_lum
    };
    10000.0 * pq_eotf((e2 * e_max).clamp(0.0, 1.0))
}

fn hdr_rgba16_to_srgb_rgba8(
    rgba16_bytes: &[u8],
    width: u32,
    height: u32,
    primaries: u16,
    is_hlg: bool,
) -> Vec<u8> {
    let px_count = (width as usize) * (height as usize);
    let mut out = vec![0u8; px_count * 4];

    // Exact linear 3x3 matrix from source primaries to sRGB/BT.709 (D65).
    let (m, luma_w): ([[f32; 3]; 3], [f32; 3]) = match primaries {
        9 => (
            // BT.2020 -> sRGB
            [
                [1.6604910, -0.5876411, -0.0728499],
                [-0.1245505, 1.1328999, -0.0083494],
                [-0.0181508, -0.1005789, 1.1187297],
            ],
            [0.2627, 0.6780, 0.0593],
        ),
        12 => (
            // Display P3 -> sRGB
            [
                [1.2249401, -0.2249401, 0.0],
                [-0.0420569, 1.0420569, 0.0],
                [-0.0196376, -0.0786361, 1.0982737],
            ],
            [0.2289746, 0.6917385, 0.0792869],
        ),
        _ => (
            // BT.709 / sRGB identity
            [[1.0, 0.0, 0.0], [0.0, 1.0, 0.0], [0.0, 0.0, 1.0]],
            [0.2126, 0.7152, 0.0722],
        ),
    };

    // Determine effective mastering peak for PQ from image max luminance (clamped to [1000, 4000] nits).
    let l_master = if is_hlg {
        1000.0f32
    } else {
        let mut peak = 1000.0f32;
        for chunk in rgba16_bytes.chunks_exact(8).step_by(7.max(px_count / 10000)) {
            let r = f32::from(u16::from_ne_bytes([chunk[0], chunk[1]])) / 65535.0;
            let g = f32::from(u16::from_ne_bytes([chunk[2], chunk[3]])) / 65535.0;
            let b = f32::from(u16::from_ne_bytes([chunk[4], chunk[5]])) / 65535.0;
            let lr = 10000.0 * pq_eotf(r);
            let lg = 10000.0 * pq_eotf(g);
            let lb = 10000.0 * pq_eotf(b);
            let y = luma_w[0] * lr + luma_w[1] * lg + luma_w[2] * lb;
            if y > peak {
                peak = y;
            }
        }
        peak.clamp(1000.0, 4000.0)
    };

    for (i, chunk) in rgba16_bytes.chunks_exact(8).enumerate() {
        let r_n = f32::from(u16::from_ne_bytes([chunk[0], chunk[1]])) / 65535.0;
        let g_n = f32::from(u16::from_ne_bytes([chunk[2], chunk[3]])) / 65535.0;
        let b_n = f32::from(u16::from_ne_bytes([chunk[4], chunk[5]])) / 65535.0;
        let a_u8 = (u16::from_ne_bytes([chunk[6], chunk[7]]) >> 8) as u8;

        let (lr, lg, lb) = if is_hlg {
            let er = hlg_inv_oetf(r_n);
            let eg = hlg_inv_oetf(g_n);
            let eb = hlg_inv_oetf(b_n);
            let ys = (luma_w[0] * er + luma_w[1] * eg + luma_w[2] * eb).max(1e-7);
            let ootf = 1000.0 * ys.powf(0.2); // gamma = 1.2 for 1000-nit reference HLG display
            (er * ootf, eg * ootf, eb * ootf)
        } else {
            (10000.0 * pq_eotf(r_n), 10000.0 * pq_eotf(g_n), 10000.0 * pq_eotf(b_n))
        };

        let y_in = (luma_w[0] * lr + luma_w[1] * lg + luma_w[2] * lb).max(0.0);
        let (tr, tg, tb) = if y_in > 1e-6 {
            let y_out = bt2390_tonemap_nits(y_in, l_master);
            let scale = (y_out / y_in) / 203.0;
            (lr * scale, lg * scale, lb * scale)
        } else {
            (0.0, 0.0, 0.0)
        };

        // Gamut matrix to linear sRGB.
        let sr = m[0][0] * tr + m[0][1] * tg + m[0][2] * tb;
        let sg = m[1][0] * tr + m[1][1] * tg + m[1][2] * tb;
        let sb = m[2][0] * tr + m[2][1] * tg + m[2][2] * tb;

        let base = i * 4;
        out[base] = srgb_oetf(sr);
        out[base + 1] = srgb_oetf(sg);
        out[base + 2] = srgb_oetf(sb);
        out[base + 3] = a_u8;
    }

    out
}

fn convert_rgba8_to_srgb_in_place(
    mut rgba: Vec<u8>,
    icc: Option<&[u8]>,
    nclx: Option<&NclxSummary>,
    color_path: ColorPath,
) -> Result<Vec<u8>, String> {
    match color_path {
        ColorPath::SrgbDirect => Ok(rgba),
        ColorPath::IccToSrgb | ColorPath::CicpWideGamutToSrgb => {
            let src = if color_path == ColorPath::IccToSrgb {
                let icc_bytes = icc.ok_or("missing ICC bytes for IccToSrgb")?;
                ColorProfile::new_from_slice(icc_bytes)
                    .map_err(|e| format!("moxcms ICC parse failed: {e:?}"))?
            } else {
                let n = nclx.ok_or("missing nclx for CicpWideGamutToSrgb")?;
                match n.primaries {
                    12 => ColorProfile::new_display_p3(),
                    9 => ColorProfile::new_bt2020(),
                    11 => ColorProfile::new_dci_p3(),
                    _ => {
                        let cp = CicpColorPrimaries::try_from(n.primaries as u8)
                            .map_err(|_| format!("unsupported CICP primaries {}", n.primaries))?;
                        let tc = TransferCharacteristics::try_from(n.transfer as u8)
                            .unwrap_or(TransferCharacteristics::Srgb);
                        ColorProfile::new_from_cicp(CicpProfile {
                            color_primaries: cp,
                            transfer_characteristics: tc,
                            matrix_coefficients: MoxMatrix::Identity,
                            full_range: true,
                        })
                    }
                }
            };
            let dst = ColorProfile::new_srgb();
            let opts = TransformOptions {
                rendering_intent: RenderingIntent::Perceptual,
                ..TransformOptions::default()
            };
            let xform = src
                .create_transform_8bit(Layout::Rgba, &dst, Layout::Rgba, opts)
                .map_err(|e| format!("moxcms transform failed: {e:?}"))?;
            // Transform in small 64 KiB stripes to avoid duplicating a 192 MiB 48 MP frame!
            const STRIPE_BYTES: usize = 64 * 1024;
            let mut scratch = vec![0u8; STRIPE_BYTES];
            for chunk in rgba.chunks_mut(STRIPE_BYTES) {
                let dst_slice = &mut scratch[..chunk.len()];
                xform
                    .transform(chunk, dst_slice)
                    .map_err(|e| format!("moxcms execute failed: {e:?}"))?;
                for (d, s) in dst_slice.chunks_exact_mut(4).zip(chunk.chunks_exact(4)) {
                    d[3] = s[3];
                }
                chunk.copy_from_slice(dst_slice);
            }
            Ok(rgba)
        }
        ColorPath::HdrPqToneMapToSrgb
        | ColorPath::HdrHlgToneMapToSrgb
        | ColorPath::UnsupportedColor => Err("invalid 8-bit color path".into()),
    }
}

pub fn decode_and_prepare(
    bytes: &[u8],
    policy: &PrepPolicy,
    mode: CleanMode,
    cancel: &AtomicBool,
    fix_imir: bool,
    apply_color_mgmt: bool,
) -> Result<(RgbaImage, PrepOutput), String> {
    let t0 = Instant::now();
    if cancel.load(Ordering::Relaxed) {
        return Err("cancelled before probe".into());
    }
    let probe = probe_and_guard(bytes, policy)?;
    if cancel.load(Ordering::Relaxed) {
        return Err("cancelled after probe".into());
    }

    let is_hdr_transfer = matches!(
        probe.color_path,
        ColorPath::HdrPqToneMapToSrgb | ColorPath::HdrHlgToneMapToSrgb
    );
    let layout = if is_hdr_transfer && apply_color_mgmt {
        PixelLayout::Rgba16
    } else {
        PixelLayout::Rgba8
    };

    let ctx = Context::open(bytes).map_err(|e| format!("open: {e}"))?;
    let primary = ctx.meta.primary;
    let props = ctx.props(primary).map_err(|e| format!("props: {e}"))?;
    let icc = ctx.declared_icc(primary).map_err(|e| format!("icc: {e}"))?;

    let opts = DecodeOptions::default()
        .with_layout(layout)
        .with_max_pixels(Some(policy.max_pixels))
        .with_transforms(!fix_imir)
        .with_alpha(true)
        .with_strict(false);

    let t_dec = Instant::now();
    let decoded = heic_rs::decode(bytes, &opts).map_err(|e| format!("heic-rs decode: {e}"))?;
    let decode_ms = t_dec.elapsed().as_secs_f64() * 1000.0;

    if cancel.load(Ordering::Relaxed) {
        return Err("cancelled after decode".into());
    }

    let (transformed, imir_workaround_applied) = if fix_imir {
        apply_transforms_fixed(decoded, &props.transforms)?
    } else {
        (decoded, false)
    };

    let (w, h) = (transformed.width, transformed.height);
    let mut used_hdr_tonemap = false;

    let srgb_rgba8 = if !apply_color_mgmt {
        transformed.data
    } else if is_hdr_transfer {
        used_hdr_tonemap = true;
        let prim = probe.nclx.as_ref().map_or(9, |n| n.primaries);
        let is_hlg = probe.color_path == ColorPath::HdrHlgToneMapToSrgb;
        hdr_rgba16_to_srgb_rgba8(&transformed.data, w, h, prim, is_hlg)
    } else {
        convert_rgba8_to_srgb_in_place(transformed.data, icc, probe.nclx.as_ref(), probe.color_path)?
    };

    if cancel.load(Ordering::Relaxed) {
        return Err("cancelled after color conversion".into());
    }

    let mut img = RgbaImage::from_raw(w, h, srgb_rgba8)
        .ok_or_else(|| "RGBA8 buffer length mismatch".to_string())?;

    if mode == CleanMode::Optimized && (w > policy.optimized_max_dim || h > policy.optimized_max_dim) {
        let scale = f64::from(policy.optimized_max_dim) / f64::from(w.max(h));
        let nw = ((f64::from(w) * scale).round() as u32).max(1);
        let nh = ((f64::from(h) * scale).round() as u32).max(1);
        img = imageops::resize(&img, nw, nh, FilterType::CatmullRom);
    }

    let output_dims = img.dimensions();
    let total_ms = t0.elapsed().as_secs_f64() * 1000.0;

    Ok((
        img,
        PrepOutput {
            used_hdr_sdr_primary_only: probe.has_gain_map && !used_hdr_tonemap,
            used_hdr_tonemap,
            imir_workaround_applied,
            probe,
            output_dims,
            mode,
            decode_ms: (decode_ms * 100.0).round() / 100.0,
            total_ms: (total_ms * 100.0).round() / 100.0,
        },
    ))
}
