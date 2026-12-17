#![cfg(target_os = "macos")]

use crate::heic_prep::{CleanMode, PrepPolicy};
use crate::isobmff;
use image::RgbaImage;
use serde::Serialize;
use std::ffi::{CStr, c_char, c_void};
use std::ptr;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Instant;

type CFTypeRef = *const c_void;
type CFAllocatorRef = *const c_void;
type CFDataRef = *const c_void;
type CFStringRef = *const c_void;
type CFDictionaryRef = *const c_void;
type CFNumberRef = *const c_void;
type CFBooleanRef = *const c_void;
type CGImageSourceRef = *const c_void;
type CGImageRef = *const c_void;
type CGColorSpaceRef = *const c_void;
type CGContextRef = *const c_void;

#[repr(C)]
#[derive(Clone, Copy)]
struct CGPoint {
    x: f64,
    y: f64,
}

#[repr(C)]
#[derive(Clone, Copy)]
struct CGSize {
    width: f64,
    height: f64,
}

#[repr(C)]
#[derive(Clone, Copy)]
struct CGRect {
    origin: CGPoint,
    size: CGSize,
}

#[repr(C)]
#[derive(Clone, Copy)]
struct CGAffineTransform {
    a: f64,
    b: f64,
    c: f64,
    d: f64,
    tx: f64,
    ty: f64,
}

const K_CF_NUMBER_SINT32_TYPE: i64 = 3;
const K_CF_STRING_ENCODING_UTF8: u32 = 0x0800_0100;

const K_CG_IMAGE_ALPHA_NONE: u32 = 0;
const K_CG_IMAGE_ALPHA_PREMULTIPLIED_LAST: u32 = 1;
const K_CG_IMAGE_ALPHA_NONE_SKIP_LAST: u32 = 5;
const K_CG_IMAGE_ALPHA_NONE_SKIP_FIRST: u32 = 6;
const K_CG_BITMAP_BYTE_ORDER_32_BIG: u32 = 4 << 12;
const K_CG_INTERPOLATION_HIGH: i32 = 3;

#[link(name = "CoreFoundation", kind = "framework")]
unsafe extern "C" {
    static kCFBooleanTrue: CFBooleanRef;
    static kCFBooleanFalse: CFBooleanRef;
    static kCFTypeDictionaryKeyCallBacks: c_void;
    static kCFTypeDictionaryValueCallBacks: c_void;

    fn CFRelease(cf: CFTypeRef);
    fn CFDataCreate(allocator: CFAllocatorRef, bytes: *const u8, length: isize) -> CFDataRef;
    fn CFDictionaryCreate(
        allocator: CFAllocatorRef,
        keys: *const CFTypeRef,
        values: *const CFTypeRef,
        num_values: isize,
        key_callbacks: *const c_void,
        value_callbacks: *const c_void,
    ) -> CFDictionaryRef;
    fn CFDictionaryGetValue(the_dict: CFDictionaryRef, key: CFTypeRef) -> CFTypeRef;
    fn CFNumberCreate(allocator: CFAllocatorRef, the_type: i64, value_ptr: *const c_void) -> CFNumberRef;
    fn CFNumberGetValue(number: CFNumberRef, the_type: i64, value_ptr: *mut c_void) -> bool;
    fn CFStringGetCString(
        the_string: CFStringRef,
        buffer: *mut c_char,
        buffer_size: isize,
        encoding: u32,
    ) -> bool;
}

#[link(name = "ImageIO", kind = "framework")]
unsafe extern "C" {
    static kCGImagePropertyOrientation: CFStringRef;
    static kCGImagePropertyPixelWidth: CFStringRef;
    static kCGImagePropertyPixelHeight: CFStringRef;
    static kCGImagePropertyColorModel: CFStringRef;
    static kCGImagePropertyProfileName: CFStringRef;
    static kCGImagePropertyHasAlpha: CFStringRef;
    static kCGImagePropertyExifDictionary: CFStringRef;
    static kCGImagePropertyGPSDictionary: CFStringRef;
    static kCGImagePropertyTIFFDictionary: CFStringRef;
    static kCGImagePropertyIPTCDictionary: CFStringRef;
    static kCGImageSourceShouldCache: CFStringRef;
    static kCGImageSourceShouldCacheImmediately: CFStringRef;
    static kCGImageSourceShouldAllowFloat: CFStringRef;
    static kCGImageSourceCreateThumbnailFromImageAlways: CFStringRef;
    static kCGImageSourceCreateThumbnailWithTransform: CFStringRef;
    static kCGImageSourceThumbnailMaxPixelSize: CFStringRef;
    static kCGImageSourceDecodeRequest: CFStringRef;
    static kCGImageSourceDecodeToSDR: CFStringRef;

    fn CGImageSourceCreateWithData(data: CFDataRef, options: CFDictionaryRef) -> CGImageSourceRef;
    fn CGImageSourceGetType(isrc: CGImageSourceRef) -> CFStringRef;
    fn CGImageSourceGetCount(isrc: CGImageSourceRef) -> usize;
    fn CGImageSourceCopyPropertiesAtIndex(
        isrc: CGImageSourceRef,
        index: usize,
        options: CFDictionaryRef,
    ) -> CFDictionaryRef;
    fn CGImageSourceCreateImageAtIndex(
        isrc: CGImageSourceRef,
        index: usize,
        options: CFDictionaryRef,
    ) -> CGImageRef;
    fn CGImageSourceCreateThumbnailAtIndex(
        isrc: CGImageSourceRef,
        index: usize,
        options: CFDictionaryRef,
    ) -> CGImageRef;
    fn CGImageSourceCopyAuxiliaryDataInfoAtIndex(
        isrc: CGImageSourceRef,
        index: usize,
        auxiliary_image_data_type: CFStringRef,
    ) -> CFDictionaryRef;
    static kCGImageAuxiliaryDataTypeHDRGainMap: CFStringRef;
}

#[link(name = "CoreGraphics", kind = "framework")]
unsafe extern "C" {
    static kCGColorSpaceSRGB: CFStringRef;

    fn CGColorSpaceCreateWithName(name: CFStringRef) -> CGColorSpaceRef;
    fn CGColorSpaceRelease(space: CGColorSpaceRef);
    fn CGImageGetWidth(image: CGImageRef) -> usize;
    fn CGImageGetHeight(image: CGImageRef) -> usize;
    fn CGImageGetAlphaInfo(image: CGImageRef) -> u32;
    fn CGImageGetColorSpace(image: CGImageRef) -> CGColorSpaceRef;
    fn CGColorSpaceGetName(space: CGColorSpaceRef) -> CFStringRef;
    fn CGImageRelease(image: CGImageRef);

    fn CGBitmapContextCreate(
        data: *mut c_void,
        width: usize,
        height: usize,
        bits_per_component: usize,
        bytes_per_row: usize,
        space: CGColorSpaceRef,
        bitmap_info: u32,
    ) -> CGContextRef;
    fn CGContextRelease(c: CGContextRef);
    fn CGContextSetInterpolationQuality(c: CGContextRef, quality: i32);
    fn CGContextConcatCTM(c: CGContextRef, transform: CGAffineTransform);
    fn CGContextDrawImage(c: CGContextRef, rect: CGRect, image: CGImageRef);
}

struct CfGuard(CFTypeRef);
impl Drop for CfGuard {
    fn drop(&mut self) {
        if !self.0.is_null() {
            unsafe { CFRelease(self.0) };
        }
    }
}

struct CgImageGuard(CGImageRef);
impl Drop for CgImageGuard {
    fn drop(&mut self) {
        if !self.0.is_null() {
            unsafe { CGImageRelease(self.0) };
        }
    }
}

struct CgSpaceGuard(CGColorSpaceRef);
impl Drop for CgSpaceGuard {
    fn drop(&mut self) {
        if !self.0.is_null() {
            unsafe { CGColorSpaceRelease(self.0) };
        }
    }
}

struct CgContextGuard(CGContextRef);
impl Drop for CgContextGuard {
    fn drop(&mut self) {
        if !self.0.is_null() {
            unsafe { CGContextRelease(self.0) };
        }
    }
}

fn cf_string_to_rust(s: CFStringRef) -> Option<String> {
    if s.is_null() {
        return None;
    }
    let mut buf = [0i8; 256];
    let ok = unsafe { CFStringGetCString(s, buf.as_mut_ptr(), buf.len() as isize, K_CF_STRING_ENCODING_UTF8) };
    if ok {
        let cstr = unsafe { CStr::from_ptr(buf.as_ptr()) };
        Some(cstr.to_string_lossy().into_owned())
    } else {
        None
    }
}

fn cf_dict_get_i32(dict: CFDictionaryRef, key: CFStringRef) -> Option<i32> {
    if dict.is_null() {
        return None;
    }
    let val = unsafe { CFDictionaryGetValue(dict, key) };
    if val.is_null() {
        return None;
    }
    let mut out = 0i32;
    let ok = unsafe { CFNumberGetValue(val, K_CF_NUMBER_SINT32_TYPE, (&mut out as *mut i32).cast()) };
    if ok { Some(out) } else { None }
}

fn cf_dict_has_key(dict: CFDictionaryRef, key: CFStringRef) -> bool {
    if dict.is_null() {
        return false;
    }
    !unsafe { CFDictionaryGetValue(dict, key) }.is_null()
}

fn make_cf_dict(pairs: &[(CFTypeRef, CFTypeRef)]) -> CfGuard {
    let keys: Vec<CFTypeRef> = pairs.iter().map(|p| p.0).collect();
    let vals: Vec<CFTypeRef> = pairs.iter().map(|p| p.1).collect();
    let dict = unsafe {
        CFDictionaryCreate(
            ptr::null(),
            keys.as_ptr(),
            vals.as_ptr(),
            pairs.len() as isize,
            &kCFTypeDictionaryKeyCallBacks,
            &kCFTypeDictionaryValueCallBacks,
        )
    };
    CfGuard(dict)
}

#[derive(Debug, Clone, Serialize)]
pub struct ImageIoProbe {
    pub uti: Option<String>,
    pub frame_count: usize,
    pub prop_width: u32,
    pub prop_height: u32,
    pub orientation: u32,
    pub profile_name: Option<String>,
    pub color_model: Option<String>,
    pub has_alpha_prop: bool,
    pub has_hdr_gain_map_aux: bool,
    pub has_exif: bool,
    pub has_gps: bool,
    pub has_tiff: bool,
    pub has_iptc: bool,
}

#[derive(Debug, Clone, Serialize)]
pub struct ImageIoPrepOutput {
    pub probe: ImageIoProbe,
    pub raw_cgimage_dims: (u32, u32),
    pub cgimage_colorspace: Option<String>,
    pub output_dims: (u32, u32),
    pub mode: CleanMode,
    pub used_thumbnail_api: bool,
    pub decode_ms: f64,
    pub render_ms: f64,
    pub total_ms: f64,
}

/// Apply EXIF orientation `1..=8` onto a `CGBitmapContext` of final displayed size `(dst_w, dst_h)`
/// so drawing the raw image in `(0, 0, raw_w, raw_h)` produces the upright image in one pass.
fn orientation_ctm(orient: u32, dst_w: f64, dst_h: f64) -> CGAffineTransform {
    match orient {
        2 => CGAffineTransform { a: -1.0, b: 0.0, c: 0.0, d: 1.0, tx: dst_w, ty: 0.0 },
        3 => CGAffineTransform { a: -1.0, b: 0.0, c: 0.0, d: -1.0, tx: dst_w, ty: dst_h },
        4 => CGAffineTransform { a: 1.0, b: 0.0, c: 0.0, d: -1.0, tx: 0.0, ty: dst_h },
        5 => CGAffineTransform { a: 0.0, b: -1.0, c: -1.0, d: 0.0, tx: dst_w, ty: dst_h },
        6 => CGAffineTransform { a: 0.0, b: -1.0, c: 1.0, d: 0.0, tx: 0.0, ty: dst_h },
        7 => CGAffineTransform { a: 0.0, b: 1.0, c: 1.0, d: 0.0, tx: 0.0, ty: 0.0 },
        8 => CGAffineTransform { a: 0.0, b: 1.0, c: -1.0, d: 0.0, tx: dst_w, ty: 0.0 },
        _ => CGAffineTransform { a: 1.0, b: 0.0, c: 0.0, d: 1.0, tx: 0.0, ty: 0.0 },
    }
}

/// Pure Apple ImageIO + CoreGraphics HEIC decoder (zero `heic-rs` dependency in the decode path).
/// Uses lightweight ISOBMFF container checks (rejecting sequences/`moov`/`mini`/AVIF before ImageIO)
/// plus ImageIO header inspection before allocating any pixel buffers.
pub fn decode_heic_imageio(
    bytes: &[u8],
    policy: &PrepPolicy,
    mode: CleanMode,
    cancel: &AtomicBool,
    use_thumbnail_for_optimized: bool,
) -> Result<(RgbaImage, ImageIoPrepOutput), String> {
    let t0 = Instant::now();
    if cancel.load(Ordering::Relaxed) {
        return Err("cancelled before probe".into());
    }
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

    // Lightweight ISOBMFF container pre-guard (zero heic-rs dependency).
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

    let cf_data = CfGuard(unsafe { CFDataCreate(ptr::null(), bytes.as_ptr(), bytes.len() as isize) });
    if cf_data.0.is_null() {
        return Err("CFDataCreate failed".into());
    }
    let src = CfGuard(unsafe { CGImageSourceCreateWithData(cf_data.0, ptr::null()) });
    if src.0.is_null() {
        return Err("CGImageSourceCreateWithData failed".into());
    }

    let uti = cf_string_to_rust(unsafe { CGImageSourceGetType(src.0) });
    if uti.as_deref() != Some("public.heic") && uti.as_deref() != Some("public.heif") {
        return Err(format!("ImageIO rejected non-HEIC UTI: {uti:?}"));
    }

    let frame_count = unsafe { CGImageSourceGetCount(src.0) };
    if frame_count == 0 {
        return Err("ImageIO reports 0 images".into());
    }
    if frame_count > 1 {
        return Err(format!("refusing multi-frame HEIC ({frame_count} frames)"));
    }

    let props_dict = CfGuard(unsafe { CGImageSourceCopyPropertiesAtIndex(src.0, 0, ptr::null()) });
    let prop_w = cf_dict_get_i32(props_dict.0, unsafe { kCGImagePropertyPixelWidth }).unwrap_or(0) as u32;
    let prop_h = cf_dict_get_i32(props_dict.0, unsafe { kCGImagePropertyPixelHeight }).unwrap_or(0) as u32;
    let orientation = cf_dict_get_i32(props_dict.0, unsafe { kCGImagePropertyOrientation }).unwrap_or(1) as u32;
    let profile_name = if !props_dict.0.is_null() {
        cf_string_to_rust(unsafe { CFDictionaryGetValue(props_dict.0, kCGImagePropertyProfileName) })
    } else {
        None
    };
    let color_model = if !props_dict.0.is_null() {
        cf_string_to_rust(unsafe { CFDictionaryGetValue(props_dict.0, kCGImagePropertyColorModel) })
    } else {
        None
    };
    let has_alpha_prop = if !props_dict.0.is_null() {
        unsafe { CFDictionaryGetValue(props_dict.0, kCGImagePropertyHasAlpha) == kCFBooleanTrue }
    } else {
        false
    };
    let aux_gain = CfGuard(unsafe {
        CGImageSourceCopyAuxiliaryDataInfoAtIndex(src.0, 0, kCGImageAuxiliaryDataTypeHDRGainMap)
    });
    let has_hdr_gain_map_aux = !aux_gain.0.is_null();

    let probe = ImageIoProbe {
        uti,
        frame_count,
        prop_width: prop_w,
        prop_height: prop_h,
        orientation,
        profile_name,
        color_model,
        has_alpha_prop,
        has_hdr_gain_map_aux,
        has_exif: cf_dict_has_key(props_dict.0, unsafe { kCGImagePropertyExifDictionary }),
        has_gps: cf_dict_has_key(props_dict.0, unsafe { kCGImagePropertyGPSDictionary }),
        has_tiff: cf_dict_has_key(props_dict.0, unsafe { kCGImagePropertyTIFFDictionary }),
        has_iptc: cf_dict_has_key(props_dict.0, unsafe { kCGImagePropertyIPTCDictionary }),
    };

    if prop_w == 0 || prop_h == 0 {
        return Err(format!("ImageIO reported zero dimensions ({prop_w}x{prop_h})"));
    }
    if prop_w > policy.max_width || prop_h > policy.max_height {
        return Err(format!(
            "ImageIO dimensions {prop_w}x{prop_h} exceed max {}x{}",
            policy.max_width, policy.max_height
        ));
    }
    let prop_px = u64::from(prop_w) * u64::from(prop_h);
    if prop_px > policy.max_pixels {
        return Err(format!(
            "ImageIO pixel count {prop_px} exceeds max_pixels {}",
            policy.max_pixels
        ));
    }
    if cancel.load(Ordering::Relaxed) {
        return Err("cancelled after probe".into());
    }

    let t_dec = Instant::now();
    let wants_thumb = use_thumbnail_for_optimized
        && mode == CleanMode::Optimized
        && (prop_w > policy.optimized_max_dim || prop_h > policy.optimized_max_dim);

    let cg_img = if wants_thumb {
        let max_px = policy.optimized_max_dim as i32;
        let cf_max = CfGuard(unsafe {
            CFNumberCreate(ptr::null(), K_CF_NUMBER_SINT32_TYPE, (&max_px as *const i32).cast())
        });
        let pairs = unsafe {
            [
                (kCGImageSourceCreateThumbnailFromImageAlways, kCFBooleanTrue),
                (kCGImageSourceCreateThumbnailWithTransform, kCFBooleanTrue),
                (kCGImageSourceThumbnailMaxPixelSize, cf_max.0),
                (kCGImageSourceShouldCache, kCFBooleanFalse),
                (kCGImageSourceShouldCacheImmediately, kCFBooleanTrue),
                (kCGImageSourceShouldAllowFloat, kCFBooleanFalse),
                (kCGImageSourceDecodeRequest, kCGImageSourceDecodeToSDR),
            ]
        };
        let opts = make_cf_dict(&pairs);
        CgImageGuard(unsafe { CGImageSourceCreateThumbnailAtIndex(src.0, 0, opts.0) })
    } else {
        let pairs = unsafe {
            [
                (kCGImageSourceShouldCache, kCFBooleanFalse),
                (kCGImageSourceShouldCacheImmediately, kCFBooleanTrue),
                (kCGImageSourceShouldAllowFloat, kCFBooleanFalse),
                (kCGImageSourceDecodeRequest, kCGImageSourceDecodeToSDR),
            ]
        };
        let opts = make_cf_dict(&pairs);
        CgImageGuard(unsafe { CGImageSourceCreateImageAtIndex(src.0, 0, opts.0) })
    };

    if cg_img.0.is_null() {
        return Err("ImageIO failed to decode CGImage".into());
    }
    let decode_ms = t_dec.elapsed().as_secs_f64() * 1000.0;

    let raw_w = unsafe { CGImageGetWidth(cg_img.0) } as u32;
    let raw_h = unsafe { CGImageGetHeight(cg_img.0) } as u32;
    if raw_w == 0 || raw_h == 0 {
        return Err("decoded CGImage has zero dimensions".into());
    }
    if raw_w > policy.max_width || raw_h > policy.max_height || u64::from(raw_w) * u64::from(raw_h) > policy.max_pixels {
        return Err(format!("decoded CGImage {raw_w}x{raw_h} exceeds policy limits"));
    }

    let cgimage_colorspace = unsafe {
        let cs = CGImageGetColorSpace(cg_img.0);
        if cs.is_null() { None } else { cf_string_to_rust(CGColorSpaceGetName(cs)) }
    };

    // Determine upright dimensions before downscaling.
    // Note: CGImageSourceCreateThumbnailAtIndex with WithTransform=true ALREADY applied orientation!
    // CGImageSourceCreateImageAtIndex returns raw pixels with `orientation` still to be applied.
    let apply_orient = if wants_thumb { 1 } else { orientation };
    let swapped = matches!(apply_orient, 5 | 6 | 7 | 8);
    let (upright_w, upright_h) = if swapped { (raw_h, raw_w) } else { (raw_w, raw_h) };

    let (dst_w, dst_h) = if mode == CleanMode::Optimized && !wants_thumb && (upright_w > policy.optimized_max_dim || upright_h > policy.optimized_max_dim) {
        let scale = f64::from(policy.optimized_max_dim) / f64::from(upright_w.max(upright_h));
        (
            ((f64::from(upright_w) * scale).round() as u32).max(1),
            ((f64::from(upright_h) * scale).round() as u32).max(1),
        )
    } else {
        (upright_w, upright_h)
    };

    let t_render = Instant::now();
    let alpha_info = unsafe { CGImageGetAlphaInfo(cg_img.0) };
    let has_alpha = !matches!(
        alpha_info,
        K_CG_IMAGE_ALPHA_NONE | K_CG_IMAGE_ALPHA_NONE_SKIP_LAST | K_CG_IMAGE_ALPHA_NONE_SKIP_FIRST
    );

    let srgb_space = CgSpaceGuard(unsafe { CGColorSpaceCreateWithName(kCGColorSpaceSRGB) });
    if srgb_space.0.is_null() {
        return Err("CGColorSpaceCreateWithName(kCGColorSpaceSRGB) failed".into());
    }

    let bitmap_info = if has_alpha {
        K_CG_IMAGE_ALPHA_PREMULTIPLIED_LAST | K_CG_BITMAP_BYTE_ORDER_32_BIG
    } else {
        K_CG_IMAGE_ALPHA_NONE_SKIP_LAST | K_CG_BITMAP_BYTE_ORDER_32_BIG
    };

    let mut rgba = vec![0u8; (dst_w as usize) * (dst_h as usize) * 4];
    let ctx = CgContextGuard(unsafe {
        CGBitmapContextCreate(
            rgba.as_mut_ptr().cast(),
            dst_w as usize,
            dst_h as usize,
            8,
            (dst_w as usize) * 4,
            srgb_space.0,
            bitmap_info,
        )
    });
    if ctx.0.is_null() {
        return Err("CGBitmapContextCreate failed".into());
    }

    unsafe {
        CGContextSetInterpolationQuality(ctx.0, K_CG_INTERPOLATION_HIGH);
        if apply_orient != 1 {
            let ctm = orientation_ctm(apply_orient, f64::from(dst_w), f64::from(dst_h));
            CGContextConcatCTM(ctx.0, ctm);
        }
        let draw_rect = if swapped {
            CGRect {
                origin: CGPoint { x: 0.0, y: 0.0 },
                size: CGSize { width: f64::from(dst_h), height: f64::from(dst_w) },
            }
        } else {
            CGRect {
                origin: CGPoint { x: 0.0, y: 0.0 },
                size: CGSize { width: f64::from(dst_w), height: f64::from(dst_h) },
            }
        };
        CGContextDrawImage(ctx.0, draw_rect, cg_img.0);
    }
    drop(ctx);

    if has_alpha {
        // Unpremultiply premultiplied RGBA8 back to straight RGBA8.
        for px in rgba.chunks_exact_mut(4) {
            let a = u32::from(px[3]);
            if a == 0 {
                px[0] = 0;
                px[1] = 0;
                px[2] = 0;
            } else if a < 255 {
                px[0] = ((u32::from(px[0]) * 255 + a / 2) / a).min(255) as u8;
                px[1] = ((u32::from(px[1]) * 255 + a / 2) / a).min(255) as u8;
                px[2] = ((u32::from(px[2]) * 255 + a / 2) / a).min(255) as u8;
            }
        }
    } else {
        for px in rgba.chunks_exact_mut(4) {
            px[3] = 255;
        }
    }

    let render_ms = t_render.elapsed().as_secs_f64() * 1000.0;
    let total_ms = t0.elapsed().as_secs_f64() * 1000.0;

    let img = RgbaImage::from_raw(dst_w, dst_h, rgba)
        .ok_or_else(|| "RGBA8 buffer mismatch".to_string())?;

    Ok((
        img,
        ImageIoPrepOutput {
            probe,
            raw_cgimage_dims: (raw_w, raw_h),
            cgimage_colorspace,
            output_dims: (dst_w, dst_h),
            mode,
            used_thumbnail_api: wants_thumb,
            decode_ms: (decode_ms * 100.0).round() / 100.0,
            render_ms: (render_ms * 100.0).round() / 100.0,
            total_ms: (total_ms * 100.0).round() / 100.0,
        },
    ))
}
