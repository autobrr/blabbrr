use std::fs;
use std::io::Cursor;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, mpsc};
use std::thread;
use std::time::Instant;

use fast_image_resize::images::Image as FirImage;
use fast_image_resize::{PixelType, ResizeAlg, ResizeOptions, Resizer};
use image::codecs::png::{CompressionType, FilterType, PngDecoder, PngEncoder};
use image::codecs::webp::WebPEncoder as ImageLosslessWebPEncoder;
use image::{ColorType, DynamicImage, ImageDecoder, ImageEncoder, ImageFormat, ImageReader, Limits};
use moxcms::{ColorProfile, Layout, TransformOptions};
use serde::Serialize;

const MAX_INPUT_BYTES: usize = 50 * 1024 * 1024;
const MAX_DIMENSION: u32 = 16_384;
const MAX_PIXELS: u64 = 50_000_000;
const MAX_OUTPUT_BYTES: usize = 25 * 1024 * 1024;

#[derive(Clone, Copy, Debug)]
enum Mode {
    Optimized,
    OriginalResolution,
}

#[derive(Clone, Copy, Debug)]
struct Policy {
    mode: Mode,
    quality: f32,
    max_edge: u32,
    sharp_yuv: bool,
    use_fast_resize: bool,
}

#[derive(Serialize, Debug)]
struct CaseReport {
    fixture: String,
    case: String,
    ok: bool,
    error_code: Option<String>,
    error_message: Option<String>,
    offer_original: bool,
    output_file: Option<String>,
    random_name: Option<String>,
    mime: Option<String>,
    input_bytes: usize,
    output_bytes: Option<usize>,
    width: Option<u32>,
    height: Option<u32>,
    encoder: Option<String>,
    icc_applied: bool,
    hdr_downgraded: bool,
    elapsed_ms: f64,
    peak_rss_kib: u64,
}

#[cfg(target_os = "macos")]
fn peak_rss_kib() -> u64 {
    #[repr(C)]
    struct Timeval {
        tv_sec: i64,
        tv_usec: i32,
        _pad: i32,
    }
    #[repr(C)]
    struct Rusage {
        ru_utime: Timeval,
        ru_stime: Timeval,
        ru_maxrss: i64,
        _rest: [i64; 13],
    }
    unsafe extern "C" {
        fn getrusage(who: i32, usage: *mut Rusage) -> i32;
    }
    unsafe {
        let mut usage = std::mem::zeroed::<Rusage>();
        if getrusage(0, &mut usage) == 0 && usage.ru_maxrss > 0 {
            return (usage.ru_maxrss as u64) / 1024;
        }
    }
    0
}

#[cfg(not(target_os = "macos"))]
fn peak_rss_kib() -> u64 {
    if let Ok(text) = fs::read_to_string("/proc/self/status") {
        for line in text.lines() {
            if let Some(rest) = line.strip_prefix("VmHWM:") {
                if let Some(num) = rest.split_whitespace().next() {
                    if let Ok(kb) = num.parse::<u64>() {
                        return kb;
                    }
                }
            }
        }
    }
    0
}

fn fit_within_edge(w: u32, h: u32, max_edge: u32) -> (u32, u32) {
    if max_edge == 0 || w.max(h) <= max_edge {
        return (w, h);
    }
    let scale = max_edge as f64 / w.max(h) as f64;
    (
        ((w as f64 * scale).round() as u32).max(1),
        ((h as f64 * scale).round() as u32).max(1),
    )
}

fn random_name(ext: &str) -> String {
    const ALPHA: &[u8] = b"abcdefghijklmnopqrstuvwxyz234567";
    let bytes = uuid::Uuid::new_v4().into_bytes();
    let stem: String = bytes
        .iter()
        .map(|b| ALPHA[(b & 31) as usize] as char)
        .collect();
    format!("{stem}.{ext}")
}

fn sniff_animated_gif(bytes: &[u8]) -> bool {
    if bytes.len() < 14 || (!bytes.starts_with(b"GIF87a") && !bytes.starts_with(b"GIF89a")) {
        return false;
    }
    let packed = bytes[10];
    let mut off = 13usize;
    if packed & 0x80 != 0 {
        off += 3 * (1usize << ((packed & 0x07) + 1));
    }
    let mut frames = 0u32;
    while off < bytes.len() {
        match bytes[off] {
            0x3b => break,
            0x2c => {
                frames += 1;
                if frames >= 2 {
                    return true;
                }
                if off + 10 > bytes.len() {
                    break;
                }
                let p = bytes[off + 9];
                off += 10;
                if p & 0x80 != 0 {
                    off += 3 * (1usize << ((p & 0x07) + 1));
                }
                off += 1;
                while off < bytes.len() {
                    let sub = bytes[off] as usize;
                    off += 1;
                    if sub == 0 {
                        break;
                    }
                    off += sub;
                }
            }
            0x21 => {
                off += 2;
                while off < bytes.len() {
                    let sub = bytes[off] as usize;
                    off += 1;
                    if sub == 0 {
                        break;
                    }
                    off += sub;
                }
            }
            _ => break,
        }
    }
    false
}

fn sniff_animated_webp(bytes: &[u8]) -> bool {
    if bytes.len() < 21 || &bytes[0..4] != b"RIFF" || &bytes[8..12] != b"WEBP" {
        return false;
    }
    if &bytes[12..16] == b"VP8X" && (bytes[20] & 0x02) != 0 {
        return true;
    }
    let mut off = 12usize;
    while off + 8 <= bytes.len() {
        let fourcc = &bytes[off..off + 4];
        if fourcc == b"ANIM" || fourcc == b"ANMF" {
            return true;
        }
        let sz = u32::from_le_bytes(bytes[off + 4..off + 8].try_into().unwrap()) as usize;
        let next = off + 8 + sz + (sz & 1);
        if next <= off || next > bytes.len() {
            break;
        }
        off = next;
    }
    false
}

fn detect_png_hdr_cicp(bytes: &[u8]) -> Option<u8> {
    if bytes.len() < 8 || &bytes[0..8] != b"\x89PNG\r\n\x1a\n" {
        return None;
    }
    let mut off = 8usize;
    while off + 12 <= bytes.len() {
        let len = u32::from_be_bytes(bytes[off..off + 4].try_into().unwrap()) as usize;
        let chunk = &bytes[off + 4..off + 8];
        if chunk == b"cICP" && len >= 4 && off + 12 <= bytes.len() {
            let transfer = bytes[off + 9];
            if transfer == 16 || transfer == 18 {
                return Some(transfer);
            }
        }
        if chunk == b"IDAT" || chunk == b"IEND" {
            break;
        }
        let next = off + 12 + len;
        if next <= off || next > bytes.len() {
            break;
        }
        off = next;
    }
    None
}

fn has_jpeg_gain_map(bytes: &[u8]) -> bool {
    if !bytes.starts_with(&[0xff, 0xd8, 0xff]) {
        return false;
    }
    let scan = &bytes[..bytes.len().min(262_144)];
    scan.windows(6).any(|w| w == b"hdrgm:")
        || scan
            .windows(37)
            .any(|w| w == b"http://ns.adobe.com/hdr-gain-map/1.0/")
}

fn verify_lossy_webp(bytes: &[u8]) -> Result<(), String> {
    if bytes.len() < 16 || &bytes[0..4] != b"RIFF" || &bytes[8..12] != b"WEBP" {
        return Err("Output is not a WebP RIFF container".into());
    }
    let mut off = 12usize;
    let mut saw_vp8 = false;
    let mut saw_vp8l = false;
    while off + 8 <= bytes.len() {
        let fourcc = &bytes[off..off + 4];
        let sz = u32::from_le_bytes(bytes[off + 4..off + 8].try_into().unwrap()) as usize;
        if fourcc == b"VP8 " {
            saw_vp8 = true;
        } else if fourcc == b"VP8L" {
            saw_vp8l = true;
        }
        let next = off + 8 + sz + (sz & 1);
        if next <= off || next > bytes.len() {
            break;
        }
        off = next;
    }
    if saw_vp8 && !saw_vp8l {
        Ok(())
    } else if saw_vp8l {
        Err("Expected lossy VP8 WebP, got lossless VP8L".into())
    } else {
        Err("WebP output missing VP8 bitstream".into())
    }
}

fn encode_lossy_webp_libwebp(
    rgba: &[u8],
    width: u32,
    height: u32,
    quality: f32,
    sharp_yuv: bool,
) -> Result<Vec<u8>, String> {
    unsafe {
        let mut config = std::mem::zeroed::<libwebp_sys::WebPConfig>();
        if libwebp_sys::WebPConfigInitInternal(
            &mut config,
            libwebp_sys::WebPPreset::WEBP_PRESET_DEFAULT,
            quality.clamp(1.0, 100.0),
            libwebp_sys::WEBP_ENCODER_ABI_VERSION as _,
        ) == 0
        {
            return Err("WebPConfigInitInternal failed".into());
        }
        config.lossless = 0;
        config.method = 4;
        config.use_sharp_yuv = if sharp_yuv { 1 } else { 0 };
        if libwebp_sys::WebPValidateConfig(&config) == 0 {
            return Err("WebPValidateConfig rejected settings".into());
        }

        let mut picture = std::mem::zeroed::<libwebp_sys::WebPPicture>();
        if libwebp_sys::WebPPictureInitInternal(
            &mut picture,
            libwebp_sys::WEBP_ENCODER_ABI_VERSION as _,
        ) == 0
        {
            return Err("WebPPictureInitInternal failed".into());
        }
        picture.use_argb = 1;
        picture.width = width as i32;
        picture.height = height as i32;

        let stride = (width as i32) * 4;
        if libwebp_sys::WebPPictureImportRGBA(&mut picture, rgba.as_ptr(), stride) == 0 {
            libwebp_sys::WebPPictureFree(&mut picture);
            return Err("WebPPictureImportRGBA failed".into());
        }

        let mut writer = std::mem::zeroed::<libwebp_sys::WebPMemoryWriter>();
        libwebp_sys::WebPMemoryWriterInit(&mut writer);
        picture.writer = Some(libwebp_sys::WebPMemoryWrite);
        picture.custom_ptr = (&mut writer as *mut libwebp_sys::WebPMemoryWriter).cast();

        let ok = libwebp_sys::WebPEncode(&config, &mut picture);
        let err_code = picture.error_code;
        libwebp_sys::WebPPictureFree(&mut picture);
        if ok == 0 {
            libwebp_sys::WebPMemoryWriterClear(&mut writer);
            return Err(format!("WebPEncode failed with error code {err_code:?}"));
        }

        let out = std::slice::from_raw_parts(writer.mem, writer.size).to_vec();
        libwebp_sys::WebPMemoryWriterClear(&mut writer);
        Ok(out)
    }
}

fn libwebp_version_string() -> String {
    let v = unsafe { libwebp_sys::WebPGetEncoderVersion() };
    format!("{}.{}.{}", (v >> 16) & 0xff, (v >> 8) & 0xff, v & 0xff)
}

fn convert_icc_to_srgb(rgba: &mut [u8], icc: &[u8]) -> Result<bool, String> {
    let src = ColorProfile::new_from_slice(icc)
        .map_err(|e| format!("Failed to parse source ICC profile: {e:?}"))?;
    let dst = ColorProfile::new_srgb();
    let transform = src
        .create_transform_8bit(Layout::Rgba, &dst, Layout::Rgba, TransformOptions::default())
        .map_err(|e| format!("Failed to build ICC->sRGB transform: {e:?}"))?;
    let mut out = vec![0u8; rgba.len()];
    transform
        .transform(rgba, &mut out)
        .map_err(|e| format!("ICC->sRGB transform failed: {e:?}"))?;
    rgba.copy_from_slice(&out);
    Ok(true)
}

fn resize_rgba(
    rgba: Vec<u8>,
    src_w: u32,
    src_h: u32,
    dst_w: u32,
    dst_h: u32,
    use_fast_resize: bool,
) -> Result<Vec<u8>, String> {
    if src_w == dst_w && src_h == dst_h {
        return Ok(rgba);
    }
    if use_fast_resize {
        let src = FirImage::from_vec_u8(src_w, src_h, rgba, PixelType::U8x4)
            .map_err(|e| format!("fast_image_resize src error: {e}"))?;
        let mut dst = FirImage::new(dst_w, dst_h, PixelType::U8x4);
        let mut resizer = Resizer::new();
        let options = ResizeOptions::new()
            .resize_alg(ResizeAlg::Convolution(fast_image_resize::FilterType::Lanczos3));
        resizer
            .resize(&src, &mut dst, Some(&options))
            .map_err(|e| format!("fast_image_resize error: {e}"))?;
        Ok(dst.into_vec())
    } else {
        let img = image::RgbaImage::from_raw(src_w, src_h, rgba)
            .ok_or_else(|| "Invalid RGBA buffer for resize".to_string())?;
        Ok(image::imageops::resize(&img, dst_w, dst_h, image::imageops::FilterType::Lanczos3)
            .into_raw())
    }
}

fn validate_container_complete(bytes: &[u8]) -> Result<(), (String, String, bool)> {
    if bytes.starts_with(&[0xff, 0xd8, 0xff]) {
        let mut off = 2usize;
        let mut saw_sos = false;
        while off + 4 <= bytes.len() {
            if bytes[off] != 0xff {
                break;
            }
            while off + 1 < bytes.len() && bytes[off + 1] == 0xff {
                off += 1;
            }
            if off + 1 >= bytes.len() {
                break;
            }
            let marker = bytes[off + 1];
            if marker == 0xda {
                saw_sos = true;
                off += 2;
                break;
            }
            if marker == 0xd9 {
                return Ok(());
            }
            if marker == 0x01 || (0xd0..=0xd8).contains(&marker) {
                off += 2;
                continue;
            }
            if off + 4 > bytes.len() {
                break;
            }
            let seg_len = u16::from_be_bytes([bytes[off + 2], bytes[off + 3]]) as usize;
            if seg_len < 2 || off + 2 + seg_len > bytes.len() {
                break;
            }
            off += 2 + seg_len;
        }
        if saw_sos && bytes[off..].windows(2).any(|w| w == [0xff, 0xd9]) {
            return Ok(());
        }
        return Err((
            "corrupt-input".into(),
            "JPEG file is truncated (missing scan or EOI marker)".into(),
            false,
        ));
    }
    if bytes.starts_with(b"\x89PNG\r\n\x1a\n") {
        let mut off = 8usize;
        while off + 12 <= bytes.len() {
            let len = u32::from_be_bytes(bytes[off..off + 4].try_into().unwrap()) as usize;
            let chunk = &bytes[off + 4..off + 8];
            let next = off + 12 + len;
            if next <= off || next > bytes.len() {
                break;
            }
            if chunk == b"IEND" {
                return Ok(());
            }
            off = next;
        }
        return Err((
            "corrupt-input".into(),
            "PNG file is truncated (missing IEND chunk)".into(),
            false,
        ));
    }
    if bytes.len() >= 12 && &bytes[0..4] == b"RIFF" && &bytes[8..12] == b"WEBP" {
        let riff_size = u32::from_le_bytes(bytes[4..8].try_into().unwrap()) as usize;
        if riff_size < 4 || 8 + riff_size > bytes.len() {
            return Err(("corrupt-input".into(), "WebP file is truncated".into(), false));
        }
    }
    Ok(())
}

fn prepare_bytes(
    bytes: &[u8],
    policy: Policy,
    cancel: &AtomicBool,
) -> Result<(Vec<u8>, u32, u32, String, String, bool, bool), (String, String, bool)> {
    if cancel.load(Ordering::Relaxed) {
        return Err(("cancelled".into(), "Preparation cancelled".into(), false));
    }
    if bytes.is_empty() {
        return Err(("corrupt-input".into(), "Image file is empty".into(), false));
    }
    if bytes.len() > MAX_INPUT_BYTES {
        return Err((
            "input-too-large".into(),
            "Image exceeds 50 MiB decode limit".into(),
            false,
        ));
    }
    if sniff_animated_gif(bytes) {
        return Err((
            "animated-image".into(),
            "Animated GIF cannot be cleaned without losing frames".into(),
            true,
        ));
    }
    if sniff_animated_webp(bytes) {
        return Err((
            "animated-image".into(),
            "Animated WebP cannot be cleaned without losing frames".into(),
            true,
        ));
    }
    if let Some(tc) = detect_png_hdr_cicp(bytes) {
        return Err((
            "hdr-render-failed".into(),
            format!("PNG HDR transfer function (cICP={tc}) lacks verified SDR tone map"),
            true,
        ));
    }
    validate_container_complete(bytes)?;
    let hdr_downgraded = has_jpeg_gain_map(bytes);

    let mut reader = ImageReader::new(Cursor::new(bytes))
        .with_guessed_format()
        .map_err(|e| ("corrupt-input".into(), e.to_string(), false))?;
    let Some(format) = reader.format() else {
        return Err((
            "unsupported-format".into(),
            "Unrecognized image format".into(),
            true,
        ));
    };
    if format == ImageFormat::Png {
        let dec = PngDecoder::new(Cursor::new(bytes))
            .map_err(|e| ("corrupt-input".into(), e.to_string(), false))?;
        if dec.is_apng().unwrap_or(false) {
            return Err((
                "animated-image".into(),
                "Animated PNG (APNG) cannot be cleaned without losing frames".into(),
                true,
            ));
        }
    }

    let mut limits = Limits::default();
    limits.max_image_width = Some(MAX_DIMENSION);
    limits.max_image_height = Some(MAX_DIMENSION);
    limits.max_alloc = Some(256 * 1024 * 1024);
    reader.limits(limits);

    let (raw_w, raw_h) = reader.into_dimensions().map_err(|e| match e {
        image::ImageError::Limits(_) => (
            "dimensions-too-large".into(),
            e.to_string(),
            false,
        ),
        other => ("corrupt-input".into(), other.to_string(), false),
    })?;
    if raw_w == 0 || raw_h == 0 {
        return Err(("corrupt-input".into(), "Zero image dimensions".into(), false));
    }
    if raw_w > MAX_DIMENSION || raw_h > MAX_DIMENSION {
        return Err((
            "dimensions-too-large".into(),
            format!("Dimensions {raw_w}x{raw_h} exceed {MAX_DIMENSION}px limit"),
            false,
        ));
    }
    if (raw_w as u64) * (raw_h as u64) > MAX_PIXELS {
        return Err((
            "pixels-too-large".into(),
            format!("Pixel count {} exceeds {MAX_PIXELS} limit", raw_w as u64 * raw_h as u64),
            false,
        ));
    }
    if cancel.load(Ordering::Relaxed) {
        return Err(("cancelled".into(), "Preparation cancelled".into(), false));
    }

    let mut reader2 = ImageReader::new(Cursor::new(bytes))
        .with_guessed_format()
        .map_err(|e| ("corrupt-input".into(), e.to_string(), false))?;
    let mut limits2 = Limits::default();
    limits2.max_image_width = Some(MAX_DIMENSION);
    limits2.max_image_height = Some(MAX_DIMENSION);
    limits2.max_alloc = Some(256 * 1024 * 1024);
    reader2.limits(limits2);

    let mut decoder = reader2
        .into_decoder()
        .map_err(|e| ("corrupt-input".into(), e.to_string(), false))?;
    let orientation = decoder.orientation().unwrap_or(image::metadata::Orientation::NoTransforms);
    let icc = decoder.icc_profile().ok().flatten();
    let mut dyn_img = DynamicImage::from_decoder(decoder)
        .map_err(|e| ("corrupt-input".into(), e.to_string(), false))?;

    if cancel.load(Ordering::Relaxed) {
        return Err(("cancelled".into(), "Preparation cancelled".into(), false));
    }

    dyn_img.apply_orientation(orientation);
    let rgba_img = dyn_img.to_rgba8();
    let (src_w, src_h) = rgba_img.dimensions();
    let mut rgba = rgba_img.into_raw();

    let mut icc_applied = false;
    if let Some(profile) = icc {
        if !profile.is_empty() {
            icc_applied = convert_icc_to_srgb(&mut rgba, &profile)
                .map_err(|e| ("hdr-render-failed".into(), e, true))?;
        }
    }

    if cancel.load(Ordering::Relaxed) {
        return Err(("cancelled".into(), "Preparation cancelled".into(), false));
    }

    let (dst_w, dst_h) = match policy.mode {
        Mode::Optimized => fit_within_edge(src_w, src_h, policy.max_edge),
        Mode::OriginalResolution => (src_w, src_h),
    };
    let resized = resize_rgba(rgba, src_w, src_h, dst_w, dst_h, policy.use_fast_resize)
        .map_err(|e| ("corrupt-input".into(), e, true))?;

    if cancel.load(Ordering::Relaxed) {
        return Err(("cancelled".into(), "Preparation cancelled".into(), false));
    }

    match policy.mode {
        Mode::Optimized => {
            let encoded = encode_lossy_webp_libwebp(
                &resized,
                dst_w,
                dst_h,
                policy.quality,
                policy.sharp_yuv,
            )
            .map_err(|e| ("encoder-unavailable".into(), e, true))?;
            verify_lossy_webp(&encoded)
                .map_err(|e| ("encoder-mismatch".into(), e, true))?;
            if encoded.len() > MAX_OUTPUT_BYTES {
                return Err((
                    "output-too-large".into(),
                    format!("Encoded WebP ({} bytes) exceeds 25 MiB limit", encoded.len()),
                    false,
                ));
            }
            Ok((
                encoded,
                dst_w,
                dst_h,
                "image/webp".into(),
                format!("libwebp-sys/{}", libwebp_version_string()),
                icc_applied,
                hdr_downgraded,
            ))
        }
        Mode::OriginalResolution => {
            let mut out = Vec::new();
            let enc = PngEncoder::new_with_quality(
                &mut out,
                CompressionType::Fast,
                FilterType::Adaptive,
            );
            enc.write_image(&resized, dst_w, dst_h, ColorType::Rgba8.into())
                .map_err(|e| ("encoder-unavailable".into(), e.to_string(), true))?;
            if out.len() > MAX_OUTPUT_BYTES {
                return Err((
                    "output-too-large".into(),
                    format!("Encoded PNG ({} bytes) exceeds 25 MiB limit", out.len()),
                    false,
                ));
            }
            Ok((
                out,
                dst_w,
                dst_h,
                "image/png".into(),
                "image-png/0.18.1".into(),
                icc_applied,
                hdr_downgraded,
            ))
        }
    }
}

fn prove_image_crate_lossless_only(fixture_path: &Path) -> serde_json::Value {
    let bytes = fs::read(fixture_path).expect("read small fixture");
    let img = image::load_from_memory(&bytes).expect("decode fixture").to_rgba8();
    let mut out = Vec::new();
    let enc = ImageLosslessWebPEncoder::new_lossless(&mut out);
    enc.write_image(&img, img.width(), img.height(), ColorType::Rgba8.into())
        .expect("image crate lossless webp");
    let verify = verify_lossy_webp(&out);
    serde_json::json!({
        "bytes": out.len(),
        "first_chunk": String::from_utf8_lossy(&out[12..16]),
        "rejected_by_lossy_check": verify.is_err(),
        "reason": verify.err(),
    })
}

fn run_case(
    fixture_dir: &Path,
    out_dir: &Path,
    fixture: &str,
    case: &str,
    policy: Policy,
    cancel: Arc<AtomicBool>,
) -> CaseReport {
    let path = fixture_dir.join(fixture);
    let raw = fs::read(&path).unwrap_or_default();
    let input_bytes = raw.len();
    let start = Instant::now();
    let (tx, rx) = mpsc::channel();
    let worker_raw = raw;
    let worker_cancel = cancel.clone();
    let handle = thread::spawn(move || {
        let res = prepare_bytes(&worker_raw, policy, &worker_cancel);
        let _ = tx.send(res);
    });
    let res = rx.recv().expect("worker result");
    handle.join().expect("worker join");
    let elapsed_ms = (start.elapsed().as_secs_f64() * 1000.0 * 100.0).round() / 100.0;

    match res {
        Ok((bytes, w, h, mime, encoder, icc_applied, hdr_downgraded)) => {
            let ext = if mime == "image/webp" { "webp" } else { "png" };
            let rname = random_name(ext);
            let out_name = format!("{case}.{ext}");
            let out_path = out_dir.join(&out_name);
            fs::write(&out_path, &bytes).expect("write output");
            CaseReport {
                fixture: fixture.into(),
                case: case.into(),
                ok: true,
                error_code: None,
                error_message: None,
                offer_original: false,
                output_file: Some(out_name),
                random_name: Some(rname),
                mime: Some(mime),
                input_bytes,
                output_bytes: Some(bytes.len()),
                width: Some(w),
                height: Some(h),
                encoder: Some(encoder),
                icc_applied,
                hdr_downgraded,
                elapsed_ms,
                peak_rss_kib: peak_rss_kib(),
            }
        }
        Err((code, msg, offer_original)) => CaseReport {
            fixture: fixture.into(),
            case: case.into(),
            ok: false,
            error_code: Some(code),
            error_message: Some(msg),
            offer_original,
            output_file: None,
            random_name: None,
            mime: None,
            input_bytes,
            output_bytes: None,
            width: None,
            height: None,
            encoder: None,
            icc_applied: false,
            hdr_downgraded: false,
            elapsed_ms,
            peak_rss_kib: peak_rss_kib(),
        },
    }
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let home = std::env::var("HOME").unwrap_or_else(|_| ".".into());
    let base = PathBuf::from(&home).join(".cache/agent-scratch/blabbrr-uploads/webp");
    let fixture_dir = args.get(1).map(PathBuf::from).unwrap_or_else(|| base.join("fixtures"));
    let out_dir = args.get(2).map(PathBuf::from).unwrap_or_else(|| base.join("rune-out"));
    fs::create_dir_all(&out_dir).expect("create out dir");

    let opt = Policy {
        mode: Mode::Optimized,
        quality: 85.0,
        max_edge: 2048,
        sharp_yuv: true,
        use_fast_resize: true,
    };
    let orig_png = Policy {
        mode: Mode::OriginalResolution,
        quality: 100.0,
        max_edge: 0,
        sharp_yuv: false,
        use_fast_resize: true,
    };

    let mut reports = Vec::new();
    let no_cancel = || Arc::new(AtomicBool::new(false));

    for o in 1..=8 {
        let f = format!("orient-{o}.jpg");
        reports.push(run_case(&fixture_dir, &out_dir, &f, &format!("orient-{o}-webp"), opt, no_cancel()));
        if o == 6 {
            reports.push(run_case(&fixture_dir, &out_dir, &f, "orient-6-png", orig_png, no_cancel()));
        }
    }

    reports.push(run_case(&fixture_dir, &out_dir, "home-front-door-2026-11-15-oslo.jpg", "small-webp", opt, no_cancel()));
    reports.push(run_case(&fixture_dir, &out_dir, "home-front-door-2026-11-15-oslo.jpg", "small-png", orig_png, no_cancel()));

    reports.push(run_case(&fixture_dir, &out_dir, "p3-wide.jpg", "p3-jpg-webp", opt, no_cancel()));
    reports.push(run_case(&fixture_dir, &out_dir, "p3-wide.jpg", "p3-jpg-png", orig_png, no_cancel()));
    reports.push(run_case(&fixture_dir, &out_dir, "p3-wide.png", "p3-png-webp", opt, no_cancel()));

    reports.push(run_case(&fixture_dir, &out_dir, "alpha-edges.png", "alpha-webp", opt, no_cancel()));
    reports.push(run_case(&fixture_dir, &out_dir, "alpha-edges.png", "alpha-png", orig_png, no_cancel()));

    for q in [50.0f32, 70.0, 85.0, 95.0] {
        let p = Policy { quality: q, ..opt };
        reports.push(run_case(&fixture_dir, &out_dir, "screenshot-text.png", &format!("screenshot-q{}", q as u32), p, no_cancel()));
    }
    reports.push(run_case(
        &fixture_dir,
        &out_dir,
        "screenshot-text.png",
        "screenshot-q85-nosharp",
        Policy { sharp_yuv: false, ..opt },
        no_cancel(),
    ));
    reports.push(run_case(&fixture_dir, &out_dir, "screenshot-text.png", "screenshot-png", orig_png, no_cancel()));

    for q in [50.0f32, 70.0, 95.0] {
        let p = Policy { quality: q, ..opt };
        reports.push(run_case(&fixture_dir, &out_dir, "photo-12mp.jpg", &format!("photo-12mp-q{}", q as u32), p, no_cancel()));
    }
    for (f, label) in [
        ("photo-12mp.jpg", "photo-12mp"),
        ("photo-24mp.jpg", "photo-24mp"),
        ("photo-48mp.jpg", "photo-48mp"),
    ] {
        reports.push(run_case(&fixture_dir, &out_dir, f, &format!("{label}-webp"), opt, no_cancel()));
        reports.push(run_case(&fixture_dir, &out_dir, f, &format!("{label}-png"), orig_png, no_cancel()));
    }
    reports.push(run_case(
        &fixture_dir,
        &out_dir,
        "photo-12mp.jpg",
        "photo-12mp-webp-imageops-resize",
        Policy { use_fast_resize: false, ..opt },
        no_cancel(),
    ));

    reports.push(run_case(&fixture_dir, &out_dir, "hdr-ultrahdr.jpg", "hdr-ultrahdr-webp", opt, no_cancel()));
    reports.push(run_case(&fixture_dir, &out_dir, "hdr-ultrahdr.jpg", "hdr-ultrahdr-png", orig_png, no_cancel()));
    reports.push(run_case(&fixture_dir, &out_dir, "hdr-pq-cicp.png", "hdr-pq-cicp-refusal", opt, no_cancel()));

    for (f, label) in [
        ("anim-gif.gif", "anim-gif-refusal"),
        ("static-gif.gif", "static-gif-control"),
        ("anim-apng.png", "anim-apng-refusal"),
        ("static-png-control.png", "static-png-control"),
        ("anim-webp.webp", "anim-webp-refusal"),
        ("static-webp-control.webp", "static-webp-control"),
        ("corrupt-truncated.jpg", "corrupt-truncated-refusal"),
        ("corrupt-empty.jpg", "corrupt-empty-refusal"),
        ("mislabeled-html.jpg", "mislabeled-html-refusal"),
        ("mislabeled-png-as-jpg.jpg", "mislabeled-png-as-jpg"),
        ("oversized-dims.png", "oversized-dims-refusal"),
    ] {
        reports.push(run_case(&fixture_dir, &out_dir, f, label, opt, no_cancel()));
    }

    let cancel_flag = Arc::new(AtomicBool::new(true));
    reports.push(run_case(&fixture_dir, &out_dir, "photo-12mp.jpg", "cancel-mid-batch", opt, cancel_flag));

    let lossless_probe = prove_image_crate_lossless_only(&fixture_dir.join("home-front-door-2026-11-15-oslo.jpg"));

    let summary = serde_json::json!({
        "client": "rune-rust-prototype",
        "libwebp_version": libwebp_version_string(),
        "peak_rss_kib": peak_rss_kib(),
        "image_crate_lossless_probe": lossless_probe,
        "cases": reports,
    });
    let report_path = out_dir.join("rune-report.json");
    fs::write(&report_path, serde_json::to_string_pretty(&summary).unwrap()).expect("write report");
    println!("Wrote {} cases to {}", reports.len(), report_path.display());
}
