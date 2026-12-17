use image::{GenericImageView, RgbaImage};
use serde::Serialize;
use std::fs;
use std::path::Path;

#[derive(Debug, Clone, Serialize)]
pub struct DiffStats {
    pub ref_dims: (u32, u32),
    pub got_dims: (u32, u32),
    pub dims_match: bool,
    pub psnr_rgb_db: Option<f64>,
    pub psnr_luma_db: Option<f64>,
    pub mean_abs_rgb: Option<f64>,
    pub max_abs_rgb: Option<u8>,
    pub max_abs_alpha: Option<u8>,
    pub corners_ref: [[u8; 4]; 4],
    pub corners_got: [[u8; 4]; 4],
}

fn sample_corners(img: &RgbaImage) -> [[u8; 4]; 4] {
    let (w, h) = img.dimensions();
    if w == 0 || h == 0 {
        return [[0; 4]; 4];
    }
    let dx = (w / 8).min(16).min(w - 1);
    let dy = (h / 8).min(16).min(h - 1);
    let pts = [
        (dx, dy),
        (w - 1 - dx, dy),
        (dx, h - 1 - dy),
        (w - 1 - dx, h - 1 - dy),
    ];
    pts.map(|(x, y)| img.get_pixel(x, y).0)
}

pub fn compare_images(reference: &RgbaImage, got: &RgbaImage) -> DiffStats {
    let ref_dims = reference.dimensions();
    let got_dims = got.dimensions();
    let corners_ref = sample_corners(reference);
    let corners_got = sample_corners(got);

    if ref_dims != got_dims {
        return DiffStats {
            ref_dims,
            got_dims,
            dims_match: false,
            psnr_rgb_db: None,
            psnr_luma_db: None,
            mean_abs_rgb: None,
            max_abs_rgb: None,
            max_abs_alpha: None,
            corners_ref,
            corners_got,
        };
    }

    let n = (ref_dims.0 as u64) * (ref_dims.1 as u64);
    let mut sum_sq_rgb = 0.0f64;
    let mut sum_sq_luma = 0.0f64;
    let mut sum_abs_rgb = 0u64;
    let mut max_abs_rgb = 0u8;
    let mut max_abs_alpha = 0u8;

    for (p_ref, p_got) in reference.pixels().zip(got.pixels()) {
        for c in 0..3 {
            let d = p_ref.0[c].abs_diff(p_got.0[c]);
            sum_sq_rgb += f64::from(d) * f64::from(d);
            sum_abs_rgb += u64::from(d);
            if d > max_abs_rgb {
                max_abs_rgb = d;
            }
        }
        let da = p_ref.0[3].abs_diff(p_got.0[3]);
        if da > max_abs_alpha {
            max_abs_alpha = da;
        }
        let yr = 0.2126 * f64::from(p_ref.0[0])
            + 0.7152 * f64::from(p_ref.0[1])
            + 0.0722 * f64::from(p_ref.0[2]);
        let yg = 0.2126 * f64::from(p_got.0[0])
            + 0.7152 * f64::from(p_got.0[1])
            + 0.0722 * f64::from(p_got.0[2]);
        let dy = yr - yg;
        sum_sq_luma += dy * dy;
    }

    let mse_rgb = sum_sq_rgb / (n as f64 * 3.0);
    let mse_luma = sum_sq_luma / (n as f64);
    let psnr = |mse: f64| {
        if mse <= 0.0 {
            999.0
        } else {
            10.0 * (255.0_f64 * 255.0_f64 / mse).log10()
        }
    };

    DiffStats {
        ref_dims,
        got_dims,
        dims_match: true,
        psnr_rgb_db: Some((psnr(mse_rgb) * 100.0).round() / 100.0),
        psnr_luma_db: Some((psnr(mse_luma) * 100.0).round() / 100.0),
        mean_abs_rgb: Some(((sum_abs_rgb as f64 / (n as f64 * 3.0)) * 1000.0).round() / 1000.0),
        max_abs_rgb: Some(max_abs_rgb),
        max_abs_alpha: Some(max_abs_alpha),
        corners_ref,
        corners_got,
    }
}

#[derive(Debug, Clone, Serialize)]
pub struct PngAudit {
    pub chunks: Vec<String>,
    pub disallowed_chunks: Vec<String>,
    pub leaked_markers: Vec<String>,
    pub clean: bool,
}

pub fn audit_png_metadata(path: &Path, forbidden_strings: &[&str]) -> Result<PngAudit, String> {
    let bytes = fs::read(path).map_err(|e| format!("read {}: {e}", path.display()))?;
    if bytes.len() < 8 || &bytes[..8] != b"\x89PNG\r\n\x1a\n" {
        return Err("not a PNG file".into());
    }
    let mut pos = 8usize;
    let mut chunks = Vec::new();
    let mut disallowed = Vec::new();
    let allowed = ["IHDR", "PLTE", "IDAT", "IEND", "tRNS"];
    let mut non_idat = Vec::new();
    while pos + 12 <= bytes.len() {
        let len = u32::from_be_bytes(bytes[pos..pos + 4].try_into().unwrap()) as usize;
        let kind = String::from_utf8_lossy(&bytes[pos + 4..pos + 8]).to_string();
        if !allowed.contains(&kind.as_str()) {
            disallowed.push(kind.clone());
        }
        let end = pos
            .checked_add(12)
            .and_then(|p| p.checked_add(len))
            .ok_or_else(|| "overflow reading PNG chunks".to_string())?;
        if kind != "IDAT" && end <= bytes.len() {
            non_idat.extend_from_slice(&bytes[pos..end]);
        }
        chunks.push(kind);
        pos = end;
    }
    if pos < bytes.len() {
        non_idat.extend_from_slice(&bytes[pos..]);
    }

    let mut leaked = Vec::new();
    for needle in forbidden_strings {
        if non_idat
            .windows(needle.len())
            .any(|w| w.eq_ignore_ascii_case(needle.as_bytes()))
        {
            leaked.push((*needle).to_string());
        }
    }

    let clean = disallowed.is_empty() && leaked.is_empty();
    Ok(PngAudit {
        chunks,
        disallowed_chunks: disallowed,
        leaked_markers: leaked,
        clean,
    })
}

#[cfg(target_os = "macos")]
pub fn read_vm_hwm_kib() -> Option<u64> {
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
            return Some((usage.ru_maxrss as u64) / 1024);
        }
    }
    None
}

#[cfg(not(target_os = "macos"))]
pub fn read_vm_hwm_kib() -> Option<u64> {
    let text = fs::read_to_string("/proc/self/status").ok()?;
    for line in text.lines() {
        if let Some(rest) = line.strip_prefix("VmHWM:") {
            let kb = rest.split_whitespace().next()?.parse::<u64>().ok()?;
            return Some(kb);
        }
    }
    None
}

#[cfg(target_os = "macos")]
pub fn read_vm_rss_kib() -> Option<u64> {
    read_vm_hwm_kib()
}

#[cfg(not(target_os = "macos"))]
pub fn read_vm_rss_kib() -> Option<u64> {
    let text = fs::read_to_string("/proc/self/status").ok()?;
    for line in text.lines() {
        if let Some(rest) = line.strip_prefix("VmRSS:") {
            let kb = rest.split_whitespace().next()?.parse::<u64>().ok()?;
            return Some(kb);
        }
    }
    None
}

pub fn load_rgba(path: &Path) -> Result<RgbaImage, String> {
    let dyn_img = image::open(path).map_err(|e| format!("open {}: {e}", path.display()))?;
    let (w, h) = dyn_img.dimensions();
    if w == 0 || h == 0 {
        return Err("empty image".into());
    }
    Ok(dyn_img.to_rgba8())
}
