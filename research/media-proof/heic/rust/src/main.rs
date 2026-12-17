mod heic_prep;
#[cfg(target_os = "macos")]
mod imageio_macos;
mod isobmff;
mod metrics;

use heic_prep::{CleanMode, PrepOutput, PrepPolicy, decode_and_prepare, probe_and_guard};
use metrics::{DiffStats, PngAudit, audit_png_metadata, compare_images, load_rgba, read_vm_hwm_kib, read_vm_rss_kib};
use moxcms::ColorProfile;
use serde::Serialize;
use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::atomic::AtomicBool;
use uuid::Uuid;

#[derive(Debug, Serialize)]
struct CaseResult {
    name: String,
    category: String,
    expected: String,
    passed: bool,
    input_bytes: usize,
    raw_heic_rs_outcome: Option<String>,
    raw_diff: Option<DiffStats>,
    hardened_outcome: String,
    prep: Option<PrepOutput>,
    hardened_diff_original: Option<DiffStats>,
    hardened_diff_optimized: Option<DiffStats>,
    optimized_dims: Option<(u32, u32)>,
    png_audit_original: Option<PngAudit>,
    png_audit_optimized: Option<PngAudit>,
    isolated_peak_rss_mib: Option<f64>,
    isolated_decode_ms: Option<f64>,
    notes: Vec<String>,
}

#[derive(Debug, Serialize)]
struct BatchResult {
    concurrency: usize,
    items_total: usize,
    items_succeeded: usize,
    items_cancelled: usize,
    total_ms: f64,
    peak_rss_mib: Option<f64>,
}

#[derive(Debug, Serialize)]
struct SuiteReport {
    crate_versions: serde_json::Value,
    policy: PrepPolicy,
    cases: Vec<CaseResult>,
    batch_normal: BatchResult,
    batch_cancelled: BatchResult,
    suite_peak_rss_mib: Option<f64>,
}

fn pad_icc4(mut bytes: Vec<u8>) -> Vec<u8> {
    while bytes.len() % 4 != 0 {
        bytes.push(0);
    }
    let len = bytes.len() as u32;
    if bytes.len() >= 80 {
        bytes[0..4].copy_from_slice(&len.to_be_bytes());
        // Ensure ICC v2/v4 standard D50 PCS illuminant at header bytes 68..80 (X=0.9642, Y=1.0, Z=0.8249).
        bytes[68..72].copy_from_slice(&0x0000_f6d6u32.to_be_bytes());
        bytes[72..76].copy_from_slice(&0x0001_0000u32.to_be_bytes());
        bytes[76..80].copy_from_slice(&0x0000_d32du32.to_be_bytes());
    }
    bytes
}

fn write_p3_icc(out: &Path) -> Result<(), String> {
    let p3 = ColorProfile::new_display_p3();
    let bytes = pad_icc4(
        p3.encode()
            .map_err(|e| format!("moxcms Display P3 encode failed: {e:?}"))?,
    );
    fs::write(out, &bytes).map_err(|e| format!("write {}: {e}", out.display()))?;
    println!("wrote Display P3 ICC ({} bytes) to {}", bytes.len(), out.display());
    Ok(())
}

fn write_srgb_icc(out: &Path) -> Result<(), String> {
    let srgb = ColorProfile::new_srgb();
    let bytes = pad_icc4(
        srgb.encode()
            .map_err(|e| format!("moxcms sRGB encode failed: {e:?}"))?,
    );
    fs::write(out, &bytes).map_err(|e| format!("write {}: {e}", out.display()))?;
    println!("wrote sRGB ICC ({} bytes) to {}", bytes.len(), out.display());
    Ok(())
}

fn make_edge_fixtures(dir: &Path) -> Result<(), String> {
    // 1. Clean aperture `clap` on a 512x384 image: crop 320x240 with offset (+40, -24)
    let base = fs::read(dir.join("orient_rot0.heic"))
        .map_err(|e| format!("read orient_rot0.heic: {e}"))?;
    let base_primary = heic_rs::context::Context::open(&base)
        .map_err(|e| format!("open orient_rot0: {e}"))?
        .meta
        .primary;
    let clap = isobmff::make_clap_box(320, 1, 240, 1, 40, 1, -24, 1);
    let clap_bytes = isobmff::inject_clap(&base, base_primary, &clap, true)?;
    fs::write(dir.join("crop_clap.heic"), &clap_bytes).map_err(|e| e.to_string())?;

    // 2. `clap` + `irot` (90 CW) in ipma order (clap before irot)
    let rot90 = fs::read(dir.join("orient_rot90.heic"))
        .map_err(|e| format!("read orient_rot90.heic: {e}"))?;
    let rot90_ctx = heic_rs::context::Context::open(&rot90)
        .map_err(|e| format!("open orient_rot90: {e}"))?;
    let rot90_primary = rot90_ctx.meta.primary;
    let rot90_props = rot90_ctx.props(rot90_primary).map_err(|e| format!("{e}"))?;
    let (r90_w, r90_h) = rot90_ctx.coded_size(rot90_primary, &rot90_props).map_err(|e| format!("{e}"))?;
    let clap_r90 = if r90_w >= r90_h {
        isobmff::make_clap_box(320, 1, 240, 1, 40, 1, -24, 1)
    } else {
        isobmff::make_clap_box(240, 1, 320, 1, 24, 1, -40, 1)
    };
    let clap_rot90 = isobmff::inject_clap(&rot90, rot90_primary, &clap_r90, true)?;
    fs::write(dir.join("crop_clap_rot90.heic"), &clap_rot90).map_err(|e| e.to_string())?;

    // 3. Apple HDR gain-map auxiliary item (`auxC` = urn:com:apple:photo:2020:aux:hdrgainmap)
    let alpha_p3 = fs::read(dir.join("base_p3_with_aux.heic"))
        .map_err(|e| format!("read base_p3_with_aux.heic: {e}"))?;
    let gainmap = isobmff::replace_auxc_urn(&alpha_p3, "urn:com:apple:photo:2020:aux:hdrgainmap")?;
    fs::write(dir.join("hdr_sdr_primary_gainmap.heic"), &gainmap).map_err(|e| e.to_string())?;

    // 4. Oversized header bomb (`ispe` claims 30000 x 30000 = 900 MP)
    let bomb = isobmff::patch_ispe(&base, 0, 30_000, 30_000)?;
    fs::write(dir.join("oversized_ispe_bomb.heic"), &bomb).map_err(|e| e.to_string())?;

    // 5. Grid tile bomb: take tiled 2048x1536 HEIC, patch grid's output `ispe` (nth=0) to 64x64
    // while patching the tile `ispe` (nth=1) to 8192x8192 so grid output looks tiny while tiles are huge!
    let tiled = fs::read(dir.join("sdr_srgb_tiled_2048x1536.heic"))
        .map_err(|e| format!("read sdr_srgb_tiled_2048x1536.heic: {e}"))?;
    let grid_bomb_step1 = isobmff::patch_ispe(&tiled, 0, 64, 64)?;
    let grid_bomb = isobmff::patch_ispe(&grid_bomb_step1, 1, 8192, 8192)?;
    fs::write(dir.join("oversized_grid_tile_bomb.heic"), &grid_bomb).map_err(|e| e.to_string())?;

    // 6. Malformed out-of-bounds `clap`
    let bad_clap = isobmff::make_clap_box(9999, 1, 240, 1, 0, 1, 0, 1);
    let bad_clap_bytes = isobmff::inject_clap(&base, base_primary, &bad_clap, true)?;
    fs::write(dir.join("malformed_bad_clap.heic"), &bad_clap_bytes).map_err(|e| e.to_string())?;

    // 7. Truncated HEIC (first 40%)
    let trunc = &tiled[..(tiled.len() * 2 / 5)];
    fs::write(dir.join("malformed_truncated.heic"), trunc).map_err(|e| e.to_string())?;

    // 8. Random garbage named .heic
    let garbage: Vec<u8> = (0..4096u32).map(|i| ((i * 73 + 19) & 0xFF) as u8).collect();
    fs::write(dir.join("mislabeled_garbage.heic"), &garbage).map_err(|e| e.to_string())?;

    // 9. Compact HEIF (`mif3` / `mini`) refusal fixture if not already generated by heif-enc
    let mini_path = dir.join("mini_compact.heic");
    if !mini_path.exists() {
        let mut mini = Vec::new();
        mini.extend_from_slice(&20u32.to_be_bytes());
        mini.extend_from_slice(b"ftyp");
        mini.extend_from_slice(b"mif3");
        mini.extend_from_slice(&0u32.to_be_bytes());
        mini.extend_from_slice(b"heic");
        mini.extend_from_slice(&16u32.to_be_bytes());
        mini.extend_from_slice(b"mini");
        mini.extend_from_slice(&[0u8; 8]);
        fs::write(&mini_path, &mini).map_err(|e| e.to_string())?;
    }

    println!("crafted edge fixtures in {}", dir.display());
    Ok(())
}

fn decode_one(args: &[String]) -> Result<(), String> {
    let input = PathBuf::from(&args[0]);
    let mode = match args[1].as_str() {
        "optimized" => CleanMode::Optimized,
        "original" => CleanMode::OriginalResolution,
        other => return Err(format!("unknown mode {other}")),
    };
    let out_dir = PathBuf::from(&args[2]);
    let fix_imir = !args.iter().any(|a| a == "--no-imir-fix");
    let color_mgmt = !args.iter().any(|a| a == "--no-color-mgmt");
    let max_pixels = args
        .iter()
        .position(|a| a == "--max-pixels")
        .and_then(|i| args.get(i + 1))
        .and_then(|v| v.parse::<u64>().ok());

    let mut policy = PrepPolicy::default();
    if let Some(mp) = max_pixels {
        policy.max_pixels = mp;
    }

    let bytes = fs::read(&input).map_err(|e| format!("read {}: {e}", input.display()))?;
    let cancel = AtomicBool::new(false);
    let res = decode_and_prepare(&bytes, &policy, mode, &cancel, fix_imir, color_mgmt);
    let peak_kib = read_vm_hwm_kib().unwrap_or(0);
    let rss_kib = read_vm_rss_kib().unwrap_or(0);

    match res {
        Ok((img, prep)) => {
            fs::create_dir_all(&out_dir).map_err(|e| e.to_string())?;
            let random_name = format!("{}.png", Uuid::new_v4());
            let out_path = out_dir.join(&random_name);
            img.save(&out_path)
                .map_err(|e| format!("save {}: {e}", out_path.display()))?;
            let payload = serde_json::json!({
                "ok": true,
                "out_file": out_path.display().to_string(),
                "random_name": random_name,
                "peak_rss_mib": ((peak_kib as f64 / 1024.0) * 100.0).round() / 100.0,
                "current_rss_mib": ((rss_kib as f64 / 1024.0) * 100.0).round() / 100.0,
                "prep": prep,
            });
            println!("{}", serde_json::to_string(&payload).unwrap());
            Ok(())
        }
        Err(err) => {
            let payload = serde_json::json!({
                "ok": false,
                "error": err,
                "peak_rss_mib": ((peak_kib as f64 / 1024.0) * 100.0).round() / 100.0,
                "current_rss_mib": ((rss_kib as f64 / 1024.0) * 100.0).round() / 100.0,
            });
            println!("{}", serde_json::to_string(&payload).unwrap());
            Ok(())
        }
    }
}

fn run_isolated_measure(exe: &Path, input: &Path, mode: &str, out_dir: &Path) -> Option<(f64, Option<f64>)> {
    let out = Command::new(exe)
        .arg("decode-one")
        .arg(input)
        .arg(mode)
        .arg(out_dir)
        .output()
        .ok()?;
    let stdout = String::from_utf8_lossy(&out.stdout);
    let val: serde_json::Value = serde_json::from_str(stdout.trim()).ok()?;
    let peak = val.get("peak_rss_mib")?.as_f64()?;
    let dec_ms = val
        .get("prep")
        .and_then(|p| p.get("decode_ms"))
        .and_then(|v| v.as_f64());
    Some((peak, dec_ms))
}

fn verify_suite(fixtures_dir: &Path, ref_dir: &Path, out_dir: &Path) -> Result<(), String> {
    fs::create_dir_all(out_dir).map_err(|e| e.to_string())?;
    let exe = env::current_exe().map_err(|e| e.to_string())?;
    let policy = PrepPolicy::default();
    let cancel = AtomicBool::new(false);

    let forbidden_markers = [
        "GPSLatitude",
        "Apple",
        "iPhone",
        "Test Person",
        "37.3349",
        "SECRET_MAKER_NOTE",
        "Display P3",
        "Exif",
    ];

    struct Spec {
        file: &'static str,
        category: &'static str,
        expected: &'static str, // "pass" | "reject"
        ref_png: Option<&'static str>,
        measure_isolated: bool,
        min_psnr_luma: f64,
        min_psnr_rgb: f64,
    }

    let specs = vec![
        Spec { file: "sdr_srgb_tiled_2048x1536.heic", category: "sdr-tiled", expected: "pass", ref_png: Some("sdr_srgb_tiled_2048x1536.ref.png"), measure_isolated: true, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "orient_rot0.heic", category: "orientation", expected: "pass", ref_png: Some("orient_rot0.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "orient_rot90.heic", category: "orientation", expected: "pass", ref_png: Some("orient_rot90.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "orient_rot180.heic", category: "orientation", expected: "pass", ref_png: Some("orient_rot180.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "orient_rot270.heic", category: "orientation", expected: "pass", ref_png: Some("orient_rot270.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "orient_fliph.heic", category: "orientation-mirror", expected: "pass", ref_png: Some("orient_fliph.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "orient_flipv.heic", category: "orientation-mirror", expected: "pass", ref_png: Some("orient_flipv.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "orient_rot90_fliph.heic", category: "orientation-mirror", expected: "pass", ref_png: Some("orient_rot90_fliph.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "orient_rot270_fliph.heic", category: "orientation-mirror", expected: "pass", ref_png: Some("orient_rot270_fliph.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "orient_rot90_with_exif.heic", category: "orientation-exif-conflict", expected: "pass", ref_png: Some("orient_rot90_with_exif.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "crop_clap.heic", category: "crop-clap", expected: "pass", ref_png: Some("crop_clap.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "crop_clap_rot90.heic", category: "crop-clap", expected: "pass", ref_png: Some("crop_clap_rot90.ref.png"), measure_isolated: false, min_psnr_luma: 42.0, min_psnr_rgb: 38.0 },
        Spec { file: "p3_icc_tiled.heic", category: "wide-gamut", expected: "pass", ref_png: Some("p3_icc_tiled.srgb.ref.png"), measure_isolated: false, min_psnr_luma: 38.0, min_psnr_rgb: 35.0 },
        Spec { file: "p3_two_colr_iphone_style.heic", category: "wide-gamut", expected: "pass", ref_png: Some("p3_two_colr_iphone_style.srgb.ref.png"), measure_isolated: false, min_psnr_luma: 38.0, min_psnr_rgb: 35.0 },
        Spec { file: "p3_nclx_only_tiled.heic", category: "wide-gamut", expected: "pass", ref_png: Some("p3_nclx_only_tiled.srgb.ref.png"), measure_isolated: false, min_psnr_luma: 38.0, min_psnr_rgb: 35.0 },
        Spec { file: "hdr_sdr_primary_gainmap.heic", category: "hdr-gainmap", expected: "pass", ref_png: Some("hdr_sdr_primary_gainmap.srgb.ref.png"), measure_isolated: false, min_psnr_luma: 38.0, min_psnr_rgb: 35.0 },
        Spec { file: "hdr_10bit_pq_bt2020.heic", category: "hdr-10bit-pq", expected: "pass", ref_png: Some("hdr_10bit_pq_bt2020.sdr.ref.png"), measure_isolated: true, min_psnr_luma: 22.0, min_psnr_rgb: 20.0 },
        Spec { file: "hdr_10bit_hlg_bt2020.heic", category: "hdr-10bit-hlg", expected: "pass", ref_png: Some("hdr_10bit_hlg_bt2020.sdr.ref.png"), measure_isolated: true, min_psnr_luma: 22.0, min_psnr_rgb: 20.0 },
        Spec { file: "alpha_semitransparent.heic", category: "alpha", expected: "pass", ref_png: Some("alpha_semitransparent.ref.png"), measure_isolated: false, min_psnr_luma: 40.0, min_psnr_rgb: 36.0 },
        Spec { file: "metadata_loaded.heic", category: "metadata-strip", expected: "pass", ref_png: Some("metadata_loaded.srgb.ref.png"), measure_isolated: false, min_psnr_luma: 38.0, min_psnr_rgb: 35.0 },
        Spec { file: "photo_12mp_4032x3024.heic", category: "scale-12mp", expected: "pass", ref_png: Some("photo_12mp_4032x3024.ref.png"), measure_isolated: true, min_psnr_luma: 40.0, min_psnr_rgb: 36.0 },
        Spec { file: "photo_24mp_5712x4284.heic", category: "scale-24mp", expected: "pass", ref_png: Some("photo_24mp_5712x4284.ref.png"), measure_isolated: true, min_psnr_luma: 40.0, min_psnr_rgb: 36.0 },
        Spec { file: "photo_48mp_8064x6048.heic", category: "scale-48mp", expected: "pass", ref_png: Some("photo_48mp_8064x6048.ref.png"), measure_isolated: true, min_psnr_luma: 40.0, min_psnr_rgb: 36.0 },
        // Refusal / security cases:
        Spec { file: "sequence_animated.heic", category: "refusal-sequence", expected: "reject", ref_png: None, measure_isolated: true, min_psnr_luma: 0.0, min_psnr_rgb: 0.0 },
        Spec { file: "mini_compact.heic", category: "refusal-mini", expected: "reject", ref_png: None, measure_isolated: false, min_psnr_luma: 0.0, min_psnr_rgb: 0.0 },
        Spec { file: "oversized_ispe_bomb.heic", category: "refusal-oversized", expected: "reject", ref_png: None, measure_isolated: true, min_psnr_luma: 0.0, min_psnr_rgb: 0.0 },
        Spec { file: "oversized_grid_tile_bomb.heic", category: "refusal-grid-bomb", expected: "reject", ref_png: None, measure_isolated: true, min_psnr_luma: 0.0, min_psnr_rgb: 0.0 },
        Spec { file: "malformed_bad_clap.heic", category: "refusal-malformed", expected: "reject", ref_png: None, measure_isolated: false, min_psnr_luma: 0.0, min_psnr_rgb: 0.0 },
        Spec { file: "malformed_truncated.heic", category: "refusal-malformed", expected: "reject", ref_png: None, measure_isolated: false, min_psnr_luma: 0.0, min_psnr_rgb: 0.0 },
        Spec { file: "mislabeled_avif.heic", category: "refusal-mislabeled", expected: "reject", ref_png: None, measure_isolated: false, min_psnr_luma: 0.0, min_psnr_rgb: 0.0 },
        Spec { file: "mislabeled_jpeg.heic", category: "refusal-mislabeled", expected: "reject", ref_png: None, measure_isolated: false, min_psnr_luma: 0.0, min_psnr_rgb: 0.0 },
        Spec { file: "mislabeled_garbage.heic", category: "refusal-mislabeled", expected: "reject", ref_png: None, measure_isolated: false, min_psnr_luma: 0.0, min_psnr_rgb: 0.0 },
    ];

    let mut cases = Vec::new();

    for spec in &specs {
        let path = fixtures_dir.join(spec.file);
        if !path.exists() {
            return Err(format!("missing fixture {}", path.display()));
        }
        let bytes = fs::read(&path).map_err(|e| e.to_string())?;
        let mut notes = Vec::new();

        // Always test raw upstream heic-rs directly (to prove bugs/gaps like imir, sequence flattening, grid bomb!)
        let raw_opts = heic_rs::DecodeOptions::default()
            .with_layout(heic_rs::PixelLayout::Rgba8)
            .with_max_pixels(Some(policy.max_pixels));
        let (raw_outcome, raw_diff) = match heic_rs::decode(&bytes, &raw_opts) {
            Ok(raw_img) => {
                let mut rdiff = None;
                if let Some(rname) = spec.ref_png {
                    let rpath = ref_dir.join(rname);
                    if rpath.exists() {
                        if let (Ok(rimg), Some(gimg)) = (
                            load_rgba(&rpath),
                            image::RgbaImage::from_raw(raw_img.width, raw_img.height, raw_img.data),
                        ) {
                            rdiff = Some(compare_images(&rimg, &gimg));
                        }
                    }
                }
                (
                    Some(format!("OK {}x{}", raw_img.width, raw_img.height)),
                    rdiff,
                )
            }
            Err(e) => (Some(format!("ERR: {e}")), None),
        };

        if spec.expected == "reject" {
            let hardened = probe_and_guard(&bytes, &policy);
            let isolated = if spec.measure_isolated {
                run_isolated_measure(&exe, &path, "optimized", &out_dir.join("isolated"))
            } else {
                None
            };
            let (hardened_outcome, passed) = match hardened {
                Ok(p) => (format!("UNEXPECTED OK ({}x{})", p.displayed_dims.0, p.displayed_dims.1), false),
                Err(e) => (format!("REJECTED: {e}"), true),
            };
            if let Some(ref ro) = raw_outcome {
                if ro.starts_with("OK ") {
                    notes.push(format!("UPSTREAM GAP: raw heic-rs accepted this input ({ro}) without rejecting it!"));
                }
            }
            cases.push(CaseResult {
                name: spec.file.to_string(),
                category: spec.category.to_string(),
                expected: spec.expected.to_string(),
                passed,
                input_bytes: bytes.len(),
                raw_heic_rs_outcome: raw_outcome,
                raw_diff,
                hardened_outcome,
                prep: None,
                hardened_diff_original: None,
                hardened_diff_optimized: None,
                optimized_dims: None,
                png_audit_original: None,
                png_audit_optimized: None,
                isolated_peak_rss_mib: isolated.map(|v| v.0),
                isolated_decode_ms: isolated.and_then(|v| v.1),
                notes,
            });
            continue;
        }

        // Expected pass: run both OriginalResolution and Optimized modes!
        let orig_res = decode_and_prepare(&bytes, &policy, CleanMode::OriginalResolution, &cancel, true, true);
        let opt_res = decode_and_prepare(&bytes, &policy, CleanMode::Optimized, &cancel, true, true);

        let isolated = if spec.measure_isolated {
            run_isolated_measure(&exe, &path, "optimized", &out_dir.join("isolated"))
        } else {
            None
        };

        match (orig_res, opt_res) {
            (Ok((orig_img, orig_prep)), Ok((opt_img, opt_prep))) => {
                let stem = spec.file.trim_end_matches(".heic");
                let orig_out = out_dir.join(format!("{stem}.orig.{}.png", Uuid::new_v4()));
                let opt_out = out_dir.join(format!("{stem}.opt.{}.png", Uuid::new_v4()));
                orig_img.save(&orig_out).map_err(|e| e.to_string())?;
                opt_img.save(&opt_out).map_err(|e| e.to_string())?;

                let audit_orig = audit_png_metadata(&orig_out, &forbidden_markers)?;
                let audit_opt = audit_png_metadata(&opt_out, &forbidden_markers)?;

                let mut diff_orig = None;
                let mut diff_opt = None;
                let mut passed = audit_orig.clean && audit_opt.clean;

                if let Some(rname) = spec.ref_png {
                    let rpath = ref_dir.join(rname);
                    let rimg = load_rgba(&rpath)?;
                    let d = compare_images(&rimg, &orig_img);
                    if !d.dims_match {
                        passed = false;
                        notes.push(format!("dimension mismatch: ref {:?} vs got {:?}", d.ref_dims, d.got_dims));
                    } else {
                        let pl = d.psnr_luma_db.unwrap_or(0.0);
                        let pr = d.psnr_rgb_db.unwrap_or(0.0);
                        if pl < spec.min_psnr_luma || pr < spec.min_psnr_rgb {
                            passed = false;
                            notes.push(format!("PSNR below floor: luma={pl}dB (min {}), rgb={pr}dB (min {})", spec.min_psnr_luma, spec.min_psnr_rgb));
                        }
                    }
                    // Also check optimized mode dims <= 2048 and no enlargement.
                    let (rw, rh) = rimg.dimensions();
                    let (ow, oh) = opt_img.dimensions();
                    if rw <= 2048 && rh <= 2048 {
                        if (ow, oh) != (rw, rh) {
                            passed = false;
                            notes.push(format!("optimized enlarged or changed small image: {rw}x{rh} -> {ow}x{oh}"));
                        } else {
                            diff_opt = Some(compare_images(&rimg, &opt_img));
                        }
                    } else if ow > 2048 || oh > 2048 {
                        passed = false;
                        notes.push(format!("optimized exceeded 2048px bound: {ow}x{oh}"));
                    }
                    diff_orig = Some(d);
                }

                // Highlight if raw heic-rs failed while hardened passed (e.g., imir bug or P3 gamut!)
                if let (Some(rd), Some(hd)) = (&raw_diff, &diff_orig) {
                    if let (Some(rp), Some(hp)) = (rd.psnr_rgb_db, hd.psnr_rgb_db) {
                        if hp - rp > 5.0 {
                            notes.push(format!(
                                "Hardened wrapper improved RGB PSNR from {rp} dB (raw heic-rs) to {hp} dB (+{:.1} dB)",
                                hp - rp
                            ));
                        }
                    }
                }

                cases.push(CaseResult {
                    name: spec.file.to_string(),
                    category: spec.category.to_string(),
                    expected: spec.expected.to_string(),
                    passed,
                    input_bytes: bytes.len(),
                    raw_heic_rs_outcome: raw_outcome,
                    raw_diff,
                    hardened_outcome: format!("OK orig={:?} opt={:?}", orig_prep.output_dims, opt_prep.output_dims),
                    prep: Some(orig_prep),
                    hardened_diff_original: diff_orig,
                    hardened_diff_optimized: diff_opt,
                    optimized_dims: Some(opt_prep.output_dims),
                    png_audit_original: Some(audit_orig),
                    png_audit_optimized: Some(audit_opt),
                    isolated_peak_rss_mib: isolated.map(|v| v.0),
                    isolated_decode_ms: isolated.and_then(|v| v.1),
                    notes,
                });
            }
            (Err(e1), _) | (_, Err(e1)) => {
                cases.push(CaseResult {
                    name: spec.file.to_string(),
                    category: spec.category.to_string(),
                    expected: spec.expected.to_string(),
                    passed: false,
                    input_bytes: bytes.len(),
                    raw_heic_rs_outcome: raw_outcome,
                    raw_diff,
                    hardened_outcome: format!("ERR: {e1}"),
                    prep: None,
                    hardened_diff_original: None,
                    hardened_diff_optimized: None,
                    optimized_dims: None,
                    png_audit_original: None,
                    png_audit_optimized: None,
                    isolated_peak_rss_mib: isolated.map(|v| v.0),
                    isolated_decode_ms: isolated.and_then(|v| v.1),
                    notes,
                });
            }
        }
    }

    // Batch test (concurrency = 1, sequential queue of 5 fixtures, plus mid-batch cancellation!)
    let batch_files = [
        "sdr_srgb_tiled_2048x1536.heic",
        "p3_two_colr_iphone_style.heic",
        "orient_rot90_fliph.heic",
        "alpha_semitransparent.heic",
        "photo_12mp_4032x3024.heic",
    ];
    let t_b1 = std::time::Instant::now();
    let mut ok1 = 0usize;
    for f in &batch_files {
        let b = fs::read(fixtures_dir.join(f)).map_err(|e| e.to_string())?;
        if decode_and_prepare(&b, &policy, CleanMode::Optimized, &AtomicBool::new(false), true, true).is_ok() {
            ok1 += 1;
        }
    }
    let batch_normal = BatchResult {
        concurrency: 1,
        items_total: batch_files.len(),
        items_succeeded: ok1,
        items_cancelled: 0,
        total_ms: (t_b1.elapsed().as_secs_f64() * 1000.0 * 100.0).round() / 100.0,
        peak_rss_mib: read_vm_hwm_kib().map(|k| ((k as f64 / 1024.0) * 100.0).round() / 100.0),
    };

    let t_b2 = std::time::Instant::now();
    let cancel_mid = AtomicBool::new(false);
    let mut ok2 = 0usize;
    let mut canc2 = 0usize;
    for (idx, f) in batch_files.iter().enumerate() {
        if idx >= 2 {
            cancel_mid.store(true, std::sync::atomic::Ordering::Relaxed);
        }
        let b = fs::read(fixtures_dir.join(f)).map_err(|e| e.to_string())?;
        match decode_and_prepare(&b, &policy, CleanMode::Optimized, &cancel_mid, true, true) {
            Ok(_) => ok2 += 1,
            Err(e) if e.contains("cancelled") => canc2 += 1,
            Err(_) => {}
        }
    }
    let batch_cancelled = BatchResult {
        concurrency: 1,
        items_total: batch_files.len(),
        items_succeeded: ok2,
        items_cancelled: canc2,
        total_ms: (t_b2.elapsed().as_secs_f64() * 1000.0 * 100.0).round() / 100.0,
        peak_rss_mib: read_vm_hwm_kib().map(|k| ((k as f64 / 1024.0) * 100.0).round() / 100.0),
    };

    let report = SuiteReport {
        crate_versions: serde_json::json!({
            "heic-rs": "0.1.5",
            "moxcms": "0.8.2",
            "image": "0.25.10"
        }),
        policy,
        cases,
        batch_normal,
        batch_cancelled,
        suite_peak_rss_mib: read_vm_hwm_kib().map(|k| ((k as f64 / 1024.0) * 100.0).round() / 100.0),
    };

    let out_json = out_dir.join("rust-results.json");
    fs::write(&out_json, serde_json::to_string_pretty(&report).unwrap())
        .map_err(|e| e.to_string())?;

    let passed_count = report.cases.iter().filter(|c| c.passed).count();
    let total_count = report.cases.len();
    println!("Rust HEIC proof suite: {passed_count}/{total_count} passed -> {}", out_json.display());
    for c in &report.cases {
        let status = if c.passed { "PASS" } else { "FAIL" };
        let psnr = c
            .hardened_diff_original
            .as_ref()
            .and_then(|d| d.psnr_rgb_db)
            .map(|v| format!("{v:.1}dB"))
            .unwrap_or_else(|| "-".to_string());
        let rss = c
            .isolated_peak_rss_mib
            .map(|v| format!("{v:.1}MiB"))
            .unwrap_or_else(|| "-".to_string());
        println!(
            "[{status}] {:34} {:22} psnr={:8} rss={:9} {}",
            c.name, c.category, psnr, rss, c.hardened_outcome
        );
        for n in &c.notes {
            println!("       NOTE: {n}");
        }
    }
    Ok(())
}

#[cfg(target_os = "macos")]
fn decode_imageio_one(args: &[String]) -> Result<(), String> {
    let input = PathBuf::from(&args[0]);
    let mode = match args[1].as_str() {
        "optimized" => CleanMode::Optimized,
        "original" => CleanMode::OriginalResolution,
        other => return Err(format!("unknown mode {other}")),
    };
    let out_dir = PathBuf::from(&args[2]);
    let use_thumb = !args.iter().any(|a| a == "--no-thumb");
    let policy = PrepPolicy::default();
    let bytes = fs::read(&input).map_err(|e| format!("read {}: {e}", input.display()))?;
    let cancel = AtomicBool::new(false);
    let res = imageio_macos::decode_heic_imageio(&bytes, &policy, mode, &cancel, use_thumb);
    let peak_kib = read_vm_hwm_kib().unwrap_or(0);
    match res {
        Ok((img, prep)) => {
            fs::create_dir_all(&out_dir).map_err(|e| e.to_string())?;
            let random_name = format!("{}.png", Uuid::new_v4());
            let out_path = out_dir.join(&random_name);
            img.save(&out_path)
                .map_err(|e| format!("save {}: {e}", out_path.display()))?;
            let payload = serde_json::json!({
                "ok": true,
                "out_file": out_path.display().to_string(),
                "random_name": random_name,
                "peak_rss_mib": ((peak_kib as f64 / 1024.0) * 100.0).round() / 100.0,
                "prep": prep,
            });
            println!("{}", serde_json::to_string(&payload).unwrap());
            Ok(())
        }
        Err(err) => {
            let payload = serde_json::json!({
                "ok": false,
                "error": err,
                "peak_rss_mib": ((peak_kib as f64 / 1024.0) * 100.0).round() / 100.0,
            });
            println!("{}", serde_json::to_string(&payload).unwrap());
            Ok(())
        }
    }
}

#[cfg(target_os = "macos")]
fn run_isolated_cmd(exe: &Path, subcmd: &str, input: &Path, mode: &str, out_dir: &Path, extra: &[&str]) -> Option<serde_json::Value> {
    let mut cmd = Command::new(exe);
    cmd.arg(subcmd).arg(input).arg(mode).arg(out_dir);
    for e in extra {
        cmd.arg(e);
    }
    let out = cmd.output().ok()?;
    let stdout = String::from_utf8_lossy(&out.stdout);
    serde_json::from_str(stdout.trim()).ok()
}

#[cfg(target_os = "macos")]
fn compare_macos(fixtures_dir: &Path, out_dir: &Path, real_mode: bool) -> Result<(), String> {
    fs::create_dir_all(out_dir).map_err(|e| e.to_string())?;
    let exe = env::current_exe().map_err(|e| e.to_string())?;
    let iso_dir = out_dir.join("iso");
    fs::create_dir_all(&iso_dir).map_err(|e| e.to_string())?;

    let forbidden_markers = [
        "GPSLatitude",
        "Apple",
        "iPhone",
        "Test Person",
        "37.3349",
        "SECRET_MAKER_NOTE",
        "SYNTH_IPTC_HEIC_SECRET",
        "Display P3",
        "Exif",
    ];

    let mut files: Vec<PathBuf> = fs::read_dir(fixtures_dir)
        .map_err(|e| format!("read_dir {}: {e}", fixtures_dir.display()))?
        .filter_map(|e| e.ok().map(|x| x.path()))
        .filter(|p| {
            p.extension()
                .and_then(|s| s.to_str())
                .map(|ext| matches!(ext.to_ascii_lowercase().as_str(), "heic" | "heif"))
                .unwrap_or(false)
        })
        .collect();
    files.sort();

    let mut rows = Vec::new();
    for (idx, path) in files.iter().enumerate() {
        let raw_name = path.file_name().unwrap().to_string_lossy().to_string();
        if raw_name == "base_p3_with_aux.heic" {
            continue;
        }
        // In real-sample mode, never record personal filenames — use anonymized sample_NN label!
        let label = if real_mode {
            format!("real_sample_{:02}", idx + 1)
        } else {
            raw_name.clone()
        };
        let input_bytes = fs::metadata(path).map(|m| m.len()).unwrap_or(0);

        // 1. Run isolated heic-rs (original & optimized)
        let heic_orig = run_isolated_cmd(&exe, "decode-one", path, "original", &iso_dir, &[]);
        let heic_opt = run_isolated_cmd(&exe, "decode-one", path, "optimized", &iso_dir, &[]);

        // 2. Run isolated ImageIO (original, optimized-thumbnail, and optimized-full)
        let io_orig = run_isolated_cmd(&exe, "decode-imageio", path, "original", &iso_dir, &[]);
        let io_opt_thumb = run_isolated_cmd(&exe, "decode-imageio", path, "optimized", &iso_dir, &[]);

        // 3. Compare ImageIO original vs heic-rs original (and ImageIO vs sips reference!)
        let mut diff_io_vs_heicrs: Option<DiffStats> = None;
        let mut diff_io_vs_sips: Option<DiffStats> = None;
        let mut sips_ok = false;
        let mut audit_io_clean: Option<bool> = None;
        let mut audit_heicrs_clean: Option<bool> = None;

        let io_orig_path = io_orig.as_ref().and_then(|v| v.get("out_file")).and_then(|v| v.as_str()).map(PathBuf::from);
        let heic_orig_path = heic_orig.as_ref().and_then(|v| v.get("out_file")).and_then(|v| v.as_str()).map(PathBuf::from);

        if let Some(ref p) = io_orig_path {
            if let Ok(a) = audit_png_metadata(p, &forbidden_markers) {
                audit_io_clean = Some(a.clean);
            }
        }
        if let Some(ref p) = heic_orig_path {
            if let Ok(a) = audit_png_metadata(p, &forbidden_markers) {
                audit_heicrs_clean = Some(a.clean);
            }
        }
        if let (Some(p_io), Some(p_hr)) = (&io_orig_path, &heic_orig_path) {
            if let (Ok(img_io), Ok(img_hr)) = (load_rgba(p_io), load_rgba(p_hr)) {
                diff_io_vs_heicrs = Some(compare_images(&img_hr, &img_io));
            }
        }

        // Run `sips` independent decode -> sRGB PNG for pass cases (skip huge/refusal unless io succeeded)
        if let Some(ref p_io) = io_orig_path {
            let sips_out = iso_dir.join(format!("sips_{}.png", Uuid::new_v4()));
            let st = Command::new("/usr/bin/sips")
                .args(["-s", "format", "png", "--matchTo", "/System/Library/ColorSync/Profiles/sRGB Profile.icc"])
                .arg(path)
                .arg("--out")
                .arg(&sips_out)
                .output();
            if let Ok(o) = st {
                if o.status.success() && sips_out.exists() {
                    sips_ok = true;
                    if let (Ok(img_sips), Ok(img_io)) = (load_rgba(&sips_out), load_rgba(p_io)) {
                        diff_io_vs_sips = Some(compare_images(&img_sips, &img_io));
                    }
                    let _ = fs::remove_file(&sips_out);
                }
            }
        }

        // Clean up temporary PNGs from iso_dir to keep scratch lean (especially 48 MP PNGs!)
        for v in [&heic_orig, &heic_opt, &io_orig, &io_opt_thumb] {
            if let Some(p) = v.as_ref().and_then(|j| j.get("out_file")).and_then(|s| s.as_str()) {
                let _ = fs::remove_file(p);
            }
        }

        let io_ok = io_orig.as_ref().and_then(|v| v.get("ok")).and_then(|v| v.as_bool()).unwrap_or(false);
        let hr_ok = heic_orig.as_ref().and_then(|v| v.get("ok")).and_then(|v| v.as_bool()).unwrap_or(false);
        let psnr_str = diff_io_vs_heicrs
            .as_ref()
            .and_then(|d| d.psnr_rgb_db)
            .map(|v| format!("{v:.1}dB"))
            .unwrap_or_else(|| "-".into());
        let sips_str = diff_io_vs_sips
            .as_ref()
            .and_then(|d| d.psnr_rgb_db)
            .map(|v| format!("{v:.1}dB"))
            .unwrap_or_else(|| "-".into());
        let io_ms = io_orig.as_ref().and_then(|v| v.pointer("/prep/total_ms")).and_then(|v| v.as_f64()).unwrap_or(-1.0);
        let hr_ms = heic_orig.as_ref().and_then(|v| v.pointer("/prep/total_ms")).and_then(|v| v.as_f64()).unwrap_or(-1.0);
        let io_rss = io_orig.as_ref().and_then(|v| v.get("peak_rss_mib")).and_then(|v| v.as_f64()).unwrap_or(0.0);
        let io_opt_rss = io_opt_thumb.as_ref().and_then(|v| v.get("peak_rss_mib")).and_then(|v| v.as_f64()).unwrap_or(0.0);
        let hr_rss = heic_orig.as_ref().and_then(|v| v.get("peak_rss_mib")).and_then(|v| v.as_f64()).unwrap_or(0.0);
        println!(
            "{:32} io={:5} hr={:5} io_vs_hr={:7} io_vs_sips={:7} io={:7.1}ms/{:6.1}MiB(opt {:5.1}) hr={:7.1}ms/{:6.1}MiB",
            label, io_ok, hr_ok, psnr_str, sips_str, io_ms, io_rss, io_opt_rss, hr_ms, hr_rss
        );

        // Strip file paths before writing sanitized JSON report
        let sanitize = |v: Option<serde_json::Value>| -> Option<serde_json::Value> {
            v.map(|mut obj| {
                if let Some(m) = obj.as_object_mut() {
                    m.remove("out_file");
                }
                obj
            })
        };

        rows.push(serde_json::json!({
            "label": label,
            "input_bytes": input_bytes,
            "sips_decoded": sips_ok,
            "imageio_orig": sanitize(io_orig),
            "imageio_opt_thumb": sanitize(io_opt_thumb),
            "heic_rs_orig": sanitize(heic_orig),
            "heic_rs_opt": sanitize(heic_opt),
            "diff_imageio_vs_heic_rs": diff_io_vs_heicrs,
            "diff_imageio_vs_sips": diff_io_vs_sips,
            "audit_imageio_clean": audit_io_clean,
            "audit_heic_rs_clean": audit_heicrs_clean,
        }));
    }

    let report_path = out_dir.join(if real_mode { "macos-real-samples-comparison.json" } else { "macos-imageio-vs-heicrs.json" });
    fs::write(&report_path, serde_json::to_string_pretty(&rows).unwrap()).map_err(|e| e.to_string())?;
    println!("Saved macOS ImageIO vs heic-rs comparison -> {}", report_path.display());
    Ok(())
}

fn main() {
    let args: Vec<String> = env::args().skip(1).collect();
    let res = match args.first().map(String::as_str) {
        Some("write-p3-icc") if args.len() == 2 => write_p3_icc(Path::new(&args[1])),
        Some("write-srgb-icc") if args.len() == 2 => write_srgb_icc(Path::new(&args[1])),
        Some("make-edge-fixtures") if args.len() == 2 => make_edge_fixtures(Path::new(&args[1])),
        Some("decode-one") if args.len() >= 4 => decode_one(&args[1..]),
        #[cfg(target_os = "macos")]
        Some("decode-imageio") if args.len() >= 4 => decode_imageio_one(&args[1..]),
        #[cfg(target_os = "macos")]
        Some("compare-macos") if args.len() >= 3 => {
            let real_mode = args.iter().any(|a| a == "--real");
            compare_macos(Path::new(&args[1]), Path::new(&args[2]), real_mode)
        }
        Some("verify-suite") if args.len() == 4 => {
            verify_suite(Path::new(&args[1]), Path::new(&args[2]), Path::new(&args[3]))
        }
        _ => Err(
            "usage: blabbrr-heic-proof <write-p3-icc OUT | make-edge-fixtures DIR | decode-one IN MODE OUT | decode-imageio IN MODE OUT | compare-macos FIXTURES OUT [--real] | verify-suite FIXTURES REF OUT>".into(),
        ),
    };
    if let Err(e) = res {
        eprintln!("ERROR: {e}");
        std::process::exit(1);
    }
}
