//! Standalone hardened HEIC -> sRGB RGBA8 WASM module for #140 proof.
//! Wraps `heic-rs 0.1.5` + `moxcms 0.8.2` with the exact same security guards,
//! `imir` axis fix, Display P3 ICC/CICP -> sRGB conversion, and 10-bit PQ/HLG
//! BT.2390 tone-mapping used in the native Rust proof.

#[path = "../../rust/src/isobmff.rs"]
mod isobmff;

use heic_rs::context::Context;
use heic_rs::props::colr::Nclx;
use heic_rs::props::simple::Mirror;
use heic_rs::{DecodeOptions, PixelLayout, Transform};
use moxcms::{
    CicpColorPrimaries, CicpProfile, ColorProfile, Layout, MatrixCoefficients as MoxMatrix,
    RenderingIntent, TransferCharacteristics, TransformOptions,
};
use serde::Serialize;
use std::alloc::{self, Layout as AllocLayout};
use std::cell::RefCell;
use std::slice;

const MAX_INPUT_BYTES: usize = 50 * 1024 * 1024;
const MAX_DIM: u32 = 16_384;
const MAX_PIXELS: u64 = 50_000_000;
const MAX_GRID_PIXELS: u64 = 75_000_000;
const MAX_TILES: u64 = 512;

#[derive(Default)]
struct LastOutput {
    meta_json: Vec<u8>,
    rgba: Vec<u8>,
}

thread_local! {
    static LAST: RefCell<LastOutput> = RefCell::new(LastOutput::default());
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
enum ColorPath {
    SrgbDirect,
    IccToSrgb,
    CicpWideGamutToSrgb,
    HdrPqToneMapToSrgb,
    HdrHlgToneMapToSrgb,
    UnsupportedColor,
}

#[derive(Serialize)]
struct WasmResult {
    ok: bool,
    error: Option<String>,
    width: u32,
    height: u32,
    coded_dims: (u32, u32),
    bit_depth: u8,
    has_alpha: bool,
    has_gain_map: bool,
    gain_map_urn: Option<String>,
    color_path: Option<ColorPath>,
    imir_workaround_applied: bool,
    used_hdr_sdr_primary_only: bool,
    used_hdr_tonemap: bool,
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
    let (m, luma_w): ([[f32; 3]; 3], [f32; 3]) = match primaries {
        9 => (
            [
                [1.6604910, -0.5876411, -0.0728499],
                [-0.1245505, 1.1328999, -0.0083494],
                [-0.0181508, -0.1005789, 1.1187297],
            ],
            [0.2627, 0.6780, 0.0593],
        ),
        12 => (
            [
                [1.2249401, -0.2249401, 0.0],
                [-0.0420569, 1.0420569, 0.0],
                [-0.0196376, -0.0786361, 1.0982737],
            ],
            [0.2289746, 0.6917385, 0.0792869],
        ),
        _ => (
            [[1.0, 0.0, 0.0], [0.0, 1.0, 0.0], [0.0, 0.0, 1.0]],
            [0.2126, 0.7152, 0.0722],
        ),
    };
    let l_master = if is_hlg {
        1000.0f32
    } else {
        let mut peak = 1000.0f32;
        for chunk in rgba16_bytes.chunks_exact(8).step_by(7.max(px_count / 10000)) {
            let r = f32::from(u16::from_ne_bytes([chunk[0], chunk[1]])) / 65535.0;
            let g = f32::from(u16::from_ne_bytes([chunk[2], chunk[3]])) / 65535.0;
            let b = f32::from(u16::from_ne_bytes([chunk[4], chunk[5]])) / 65535.0;
            let y = luma_w[0] * 10000.0 * pq_eotf(r)
                + luma_w[1] * 10000.0 * pq_eotf(g)
                + luma_w[2] * 10000.0 * pq_eotf(b);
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
            let ootf = 1000.0 * ys.powf(0.2);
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

fn decode_hardened(bytes: &[u8]) -> Result<(Vec<u8>, WasmResult), String> {
    if bytes.is_empty() {
        return Err("empty input".into());
    }
    if bytes.len() > MAX_INPUT_BYTES {
        return Err("input exceeds max_input_bytes".into());
    }
    let top = isobmff::top_level_boxes(bytes)?;
    let has_moov = top.iter().any(|(k, _, _)| k == b"moov");
    let has_mini = top.iter().any(|(k, _, _)| k == b"mini");
    let (major, compat) = isobmff::read_ftyp_brands(bytes)?;
    if has_mini || &major == b"mif3" || compat.iter().any(|c| c == b"mif3") {
        return Err("unsupported compact HEIF (`mini` / `mif3`) container".into());
    }
    if &major == b"avif" || &major == b"avis" || compat.iter().any(|c| c == b"avif" || c == b"avis") {
        return Err("AVIF input rejected by HEIC decoder".into());
    }
    let seq_brand = matches!(&major, b"msf1" | b"hevc" | b"hevx")
        || compat.iter().any(|c| matches!(c, b"msf1" | b"hevc" | b"hevx"));
    if has_moov || seq_brand {
        return Err("refusing HEIC image sequence without flattening".into());
    }

    let ctx = Context::open(bytes).map_err(|e| format!("container open failed: {e}"))?;
    let primary = ctx.meta.primary;
    let p = ctx.props(primary).map_err(|e| format!("primary props failed: {e}"))?;
    let (cw, ch) = ctx.coded_size(primary, &p).map_err(|e| format!("coded_size failed: {e}"))?;
    let (tw, th) = heic_rs::transform::transformed_size(cw, ch, &p.transforms)
        .map_err(|e| format!("transformed_size failed: {e}"))?;

    for (label, w, h) in [("coded", cw, ch), ("displayed", tw, th)] {
        if w == 0 || h == 0 || w > MAX_DIM || h > MAX_DIM || u64::from(w) * u64::from(h) > MAX_PIXELS {
            return Err(format!("{label} dimensions {w}x{h} exceed bounds"));
        }
    }

    if let Some((grid, tiles)) = ctx.grid(primary).map_err(|e| format!("grid parse failed: {e}"))? {
        let count = grid.tile_count();
        if count > MAX_TILES {
            return Err(format!("grid tile count {count} exceeds max {MAX_TILES}"));
        }
        let mut sum_px = 0u64;
        for &tile_id in &tiles {
            let tp = ctx.props(tile_id).map_err(|e| format!("tile props: {e}"))?;
            let (tile_w, tile_h) = ctx.coded_size(tile_id, &tp).map_err(|e| format!("tile size: {e}"))?;
            if tile_w > MAX_DIM || tile_h > MAX_DIM {
                return Err(format!("tile {tile_id} ispe {tile_w}x{tile_h} exceeds max"));
            }
            if let Some(hvcc) = tp.hvcc.as_ref() {
                let sps = heic_rs::hevc::probe(&hvcc.parameter_sets()).map_err(|e| format!("SPS: {e}"))?;
                if sps.width > MAX_DIM || sps.height > MAX_DIM {
                    return Err(format!("tile SPS {}x{} exceeds max", sps.width, sps.height));
                }
                sum_px = sum_px.saturating_add((u64::from(sps.width) * u64::from(sps.height)).max(u64::from(tile_w) * u64::from(tile_h)));
            } else {
                sum_px = sum_px.saturating_add(u64::from(tile_w) * u64::from(tile_h));
            }
            if sum_px > MAX_GRID_PIXELS {
                return Err(format!("grid cumulative tile pixels {sum_px} exceeds limit"));
            }
        }
    } else if let Some(hvcc) = p.hvcc.as_ref() {
        let sps = heic_rs::hevc::probe(&hvcc.parameter_sets()).map_err(|e| format!("SPS: {e}"))?;
        if sps.width > MAX_DIM || sps.height > MAX_DIM || u64::from(sps.width) * u64::from(sps.height) > MAX_PIXELS {
            return Err("primary SPS exceeds policy bounds".into());
        }
    }

    let alpha_item = ctx.alpha_item(primary).map_err(|e| format!("alpha: {e}"))?;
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
    if gain_map_urn.is_none() && ctx.meta.items.iter().any(|i| &i.item_type == b"tmap") {
        gain_map_urn = Some("iso-21496-1:tmap".to_string());
    }

    let icc = ctx.declared_icc(primary).map_err(|e| format!("icc: {e}"))?;
    let declared_nclx = ctx.declared_nclx(primary).map_err(|e| format!("nclx: {e}"))?;
    let effective_nclx = if let Some(n) = declared_nclx {
        Some(n)
    } else {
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
        return Err("unsupported color profile/transfer in nclx".into());
    }

    let info = heic_rs::probe(bytes).map_err(|e| format!("probe: {e}"))?;
    let is_hdr_transfer = matches!(color_path, ColorPath::HdrPqToneMapToSrgb | ColorPath::HdrHlgToneMapToSrgb);
    let layout = if is_hdr_transfer { PixelLayout::Rgba16 } else { PixelLayout::Rgba8 };

    let opts = DecodeOptions::default()
        .with_layout(layout)
        .with_max_pixels(Some(MAX_PIXELS))
        .with_transforms(false)
        .with_alpha(true)
        .with_strict(false);

    let mut img = heic_rs::decode(bytes, &opts).map_err(|e| format!("heic-rs decode: {e}"))?;
    let mut fixed_imir = false;
    for t in &p.transforms {
        img = match *t {
            Transform::Crop(c) => heic_rs::transform::crop(img, c).map_err(|e| format!("clap crop: {e}"))?,
            Transform::Rotate(r) => heic_rs::transform::rotate(img, r),
            Transform::Mirror(m) => {
                fixed_imir = true;
                let corrected = match m {
                    Mirror::LeftRight => Mirror::TopBottom,
                    Mirror::TopBottom => Mirror::LeftRight,
                };
                heic_rs::transform::mirror(img, corrected)
            }
        };
    }

    let (w, h) = (img.width, img.height);
    let mut rgba = if is_hdr_transfer {
        let prim = effective_nclx.map_or(9, |n| n.primaries);
        hdr_rgba16_to_srgb_rgba8(&img.data, w, h, prim, color_path == ColorPath::HdrHlgToneMapToSrgb)
    } else {
        img.data
    };

    if matches!(color_path, ColorPath::IccToSrgb | ColorPath::CicpWideGamutToSrgb) {
        let src = if color_path == ColorPath::IccToSrgb {
            ColorProfile::new_from_slice(icc.ok_or("missing ICC")?)
                .map_err(|e| format!("moxcms ICC: {e:?}"))?
        } else {
            let n = effective_nclx.ok_or("missing nclx")?;
            match n.primaries {
                12 => ColorProfile::new_display_p3(),
                9 => ColorProfile::new_bt2020(),
                11 => ColorProfile::new_dci_p3(),
                _ => {
                    let cp = CicpColorPrimaries::try_from(n.primaries as u8).map_err(|_| "bad primaries")?;
                    let tc = TransferCharacteristics::try_from(n.transfer as u8).unwrap_or(TransferCharacteristics::Srgb);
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
        let xform = src
            .create_transform_8bit(
                Layout::Rgba,
                &dst,
                Layout::Rgba,
                TransformOptions {
                    rendering_intent: RenderingIntent::Perceptual,
                    ..TransformOptions::default()
                },
            )
            .map_err(|e| format!("moxcms transform: {e:?}"))?;
        const STRIPE: usize = 64 * 1024;
        let mut scratch = vec![0u8; STRIPE];
        for chunk in rgba.chunks_mut(STRIPE) {
            let dst_slice = &mut scratch[..chunk.len()];
            xform.transform(chunk, dst_slice).map_err(|e| format!("moxcms exec: {e:?}"))?;
            for (d, s) in dst_slice.chunks_exact_mut(4).zip(chunk.chunks_exact(4)) {
                d[3] = s[3];
            }
            chunk.copy_from_slice(dst_slice);
        }
    }

    let has_gain_map = gain_map_urn.is_some();
    let meta = WasmResult {
        ok: true,
        error: None,
        width: w,
        height: h,
        coded_dims: (cw, ch),
        bit_depth: info.bit_depth,
        has_alpha: alpha_item.is_some(),
        has_gain_map,
        gain_map_urn,
        color_path: Some(color_path),
        imir_workaround_applied: fixed_imir,
        used_hdr_sdr_primary_only: has_gain_map && !is_hdr_transfer,
        used_hdr_tonemap: is_hdr_transfer,
    };
    Ok((rgba, meta))
}

#[unsafe(no_mangle)]
pub extern "C" fn alloc(len: usize) -> *mut u8 {
    if len == 0 {
        return std::ptr::null_mut();
    }
    let layout = AllocLayout::from_size_align(len, 8).unwrap();
    unsafe { alloc::alloc(layout) }
}

#[unsafe(no_mangle)]
pub extern "C" fn dealloc(ptr: *mut u8, len: usize) {
    if !ptr.is_null() && len > 0 {
        let layout = AllocLayout::from_size_align(len, 8).unwrap();
        unsafe { alloc::dealloc(ptr, layout) };
    }
}

#[unsafe(no_mangle)]
pub extern "C" fn free_last_outputs() {
    LAST.with(|cell| {
        let mut last = cell.borrow_mut();
        last.meta_json = Vec::new();
        last.rgba = Vec::new();
    });
}

#[unsafe(no_mangle)]
pub extern "C" fn decode_heic_srgb(ptr: *const u8, len: usize) -> i32 {
    let bytes = if ptr.is_null() || len == 0 {
        &[][..]
    } else {
        unsafe { slice::from_raw_parts(ptr, len) }
    };
    match decode_hardened(bytes) {
        Ok((rgba, meta)) => {
            let json = serde_json::to_vec(&meta).unwrap_or_default();
            LAST.with(|cell| {
                let mut last = cell.borrow_mut();
                last.meta_json = json;
                last.rgba = rgba;
            });
            1
        }
        Err(err) => {
            let meta = WasmResult {
                ok: false,
                error: Some(err),
                width: 0,
                height: 0,
                coded_dims: (0, 0),
                bit_depth: 0,
                has_alpha: false,
                has_gain_map: false,
                gain_map_urn: None,
                color_path: None,
                imir_workaround_applied: false,
                used_hdr_sdr_primary_only: false,
                used_hdr_tonemap: false,
            };
            let json = serde_json::to_vec(&meta).unwrap_or_default();
            LAST.with(|cell| {
                let mut last = cell.borrow_mut();
                last.meta_json = json;
                last.rgba = Vec::new();
            });
            0
        }
    }
}

#[unsafe(no_mangle)]
pub extern "C" fn last_meta_ptr() -> *const u8 {
    LAST.with(|cell| cell.borrow().meta_json.as_ptr())
}

#[unsafe(no_mangle)]
pub extern "C" fn last_meta_len() -> usize {
    LAST.with(|cell| cell.borrow().meta_json.len())
}

#[unsafe(no_mangle)]
pub extern "C" fn last_rgba_ptr() -> *const u8 {
    LAST.with(|cell| cell.borrow().rgba.as_ptr())
}

#[unsafe(no_mangle)]
pub extern "C" fn last_rgba_len() -> usize {
    LAST.with(|cell| cell.borrow().rgba.len())
}
