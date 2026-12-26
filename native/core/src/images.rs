use image::{
    DynamicImage, ImageDecoder, ImageEncoder, ImageReader, Limits, RgbaImage,
    codecs::{
        jpeg::JpegEncoder,
        png::{CompressionType, FilterType as PngFilter, PngEncoder},
    },
    imageops::FilterType,
};
use moxcms::{ColorProfile, DataColorSpace, Layout, TransformOptions};
use rquickjs::{Context, Function, Object, Runtime, TypedArray};
use serde::Deserialize;
use std::io::Cursor;

#[derive(Debug, Deserialize)]
#[serde(rename_all = "lowercase")]
enum Format {
    Probe,
    Jpeg,
    Webp,
    Png,
}

#[derive(Debug, Deserialize)]
pub(crate) struct Job {
    format: Format,
    edge: u32,
    quality: u8,
}

struct Plan {
    heic: bool,
    end: usize,
    raw: (u32, u32),
    output: (u32, u32),
}

fn inspect(bytes: &[u8], edge: u32) -> rquickjs::Result<Plan> {
    let runtime = Runtime::new()?;
    let context = Context::full(&runtime)?;
    context.with(|ctx| {
        ctx.eval::<(), _>(include_str!(concat!(env!("OUT_DIR"), "/media.js")))?;
        let media: Object = ctx.globals().get("Blabbrr")?;
        let inspect: Function = media.get("inspect")?;
        let plan: Object = inspect.call((TypedArray::<u8>::new_copy(ctx, bytes)?, edge))?;
        Ok(Plan {
            heic: plan.get("heic")?,
            end: plan.get("end")?,
            raw: (plan.get("width")?, plan.get("height")?),
            output: (plan.get("x")?, plan.get("y")?),
        })
    })
}

pub(crate) enum Prepared {
    Original,
    Transparent,
    Unavailable,
    Clean(Vec<u8>),
}

pub(crate) fn prepare(bytes: &[u8], job: Job, stopped: impl Fn() -> bool) -> Option<Prepared> {
    let plan = inspect(bytes, job.edge).ok()?;
    if matches!(job.format, Format::Probe) {
        return Some(Prepared::Original);
    }
    if stopped() {
        return None;
    }
    let (mut pixels, orientation, alpha) = if plan.heic {
        let (width, height) = if cfg!(target_os = "macos") && !matches!(job.format, Format::Jpeg) {
            plan.output
        } else {
            plan.raw
        };
        #[cfg(not(target_os = "macos"))]
        let rgba = blabbrr_heic::decode(bytes, width, height)?;
        #[cfg(target_os = "macos")]
        let rgba = decode_heic_system(bytes, width, height)?;
        (
            RgbaImage::from_raw(width, height, rgba)?,
            image::metadata::Orientation::NoTransforms,
            true,
        )
    } else {
        decode(bytes, &plan, &stopped)?
    };
    if stopped() {
        return None;
    }
    if alpha && matches!(job.format, Format::Jpeg) && pixels.pixels().any(|p| p[3] != 255) {
        return Some(Prepared::Transparent);
    }
    if pixels.dimensions() != plan.output {
        pixels =
            image::imageops::resize(&pixels, plan.output.0, plan.output.1, FilterType::Triangle);
    }
    let mut picture = DynamicImage::ImageRgba8(pixels);
    picture.apply_orientation(orientation);
    if stopped() {
        return None;
    }
    let pixels = picture.as_rgba8()?;
    let bytes = match job.format {
        Format::Probe => unreachable!(),
        Format::Webp => webp(pixels, job.quality),
        Format::Jpeg => {
            let mut out = Vec::new();
            JpegEncoder::new_with_quality(&mut out, job.quality)
                .encode_image(pixels)
                .ok()
                .map(|()| out)
        }
        Format::Png => {
            let quick = png(pixels, CompressionType::Fast);
            // Photos stay as large with more effort and take seconds.
            if quick
                .as_ref()
                .is_some_and(|quick| quick.len() < pixels.len() / 4)
            {
                png(pixels, CompressionType::Level(4))
                    .into_iter()
                    .chain(quick)
                    .min_by_key(Vec::len)
            } else {
                quick
            }
        }
    };
    Some(bytes.map_or(Prepared::Unavailable, Prepared::Clean))
}

fn decode(
    bytes: &[u8],
    plan: &Plan,
    stopped: impl Fn() -> bool,
) -> Option<(RgbaImage, image::metadata::Orientation, bool)> {
    let mut reader = ImageReader::new(Cursor::new(&bytes[..plan.end]))
        .with_guessed_format()
        .ok()?;
    let mut limits = Limits::default();
    limits.max_alloc = Some(256 << 20);
    limits.max_image_width = Some(plan.raw.0);
    limits.max_image_height = Some(plan.raw.1);
    reader.limits(limits);
    let mut decoder = reader.into_decoder().ok()?;
    if decoder.dimensions() != plan.raw || decoder.total_bytes() > 256 << 20 || stopped() {
        return None;
    }
    let orientation = decoder.orientation().ok()?;
    let profile = decoder.icc_profile().ok()?;
    let decoded = DynamicImage::from_decoder(decoder).ok()?;
    let alpha = decoded.color().has_alpha();
    let mut pixels = decoded.into_rgba8();
    if let Some(icc) = profile {
        let source = ColorProfile::new_from_slice(&icc).ok()?;
        if source.color_space != DataColorSpace::Rgb
            || source
                .cicp
                .is_some_and(|c| matches!(c.transfer_characteristics as u8, 16 | 18))
        {
            return None;
        }
        let transform = source
            .create_transform_8bit(
                Layout::Rgba,
                &ColorProfile::new_srgb(),
                Layout::Rgba,
                TransformOptions::default(),
            )
            .ok()?;
        let mut row = vec![0; pixels.width() as usize * 4];
        for line in pixels.as_mut().chunks_exact_mut(row.len()) {
            transform.transform(line, &mut row).ok()?;
            line.copy_from_slice(&row);
        }
    }
    Some((pixels, orientation, alpha))
}

#[cfg(target_os = "macos")]
fn decode_heic_system(bytes: &[u8], width: u32, height: u32) -> Option<Vec<u8>> {
    unsafe extern "C" {
        fn blabbrr_decode_heic(
            bytes: *const u8,
            length: usize,
            width: u32,
            height: u32,
            rgba: *mut u8,
        ) -> bool;
    }
    let mut pixels = vec![0; width as usize * height as usize * 4];
    if !unsafe {
        blabbrr_decode_heic(
            bytes.as_ptr(),
            bytes.len(),
            width,
            height,
            pixels.as_mut_ptr(),
        )
    } {
        return None;
    }
    for pixel in pixels.as_chunks_mut::<4>().0 {
        let alpha = u16::from(pixel[3]);
        if alpha > 0 && alpha < 255 {
            for value in &mut pixel[..3] {
                *value = ((u16::from(*value) * 255 + alpha / 2) / alpha).min(255) as u8;
            }
        }
    }
    Some(pixels)
}

fn png(image: &RgbaImage, effort: CompressionType) -> Option<Vec<u8>> {
    let mut out = Vec::new();
    PngEncoder::new_with_quality(&mut out, effort, PngFilter::Adaptive)
        .write_image(
            image,
            image.width(),
            image.height(),
            image::ExtendedColorType::Rgba8,
        )
        .ok()
        .map(|()| out)
}

fn webp(image: &RgbaImage, quality: u8) -> Option<Vec<u8>> {
    let width = i32::try_from(image.width()).ok()?;
    let height = i32::try_from(image.height()).ok()?;
    let mut output = std::ptr::null_mut();
    let stride = width.checked_mul(4)?;
    unsafe {
        let size = libwebp_sys::WebPEncodeRGBA(
            image.as_ptr(),
            width,
            height,
            stride,
            quality.into(),
            &mut output,
        );
        if output.is_null() {
            return None;
        }
        let bytes = std::slice::from_raw_parts(output, size).to_vec();
        libwebp_sys::WebPFree(output.cast());
        (!bytes.is_empty()).then_some(bytes)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use moxcms::{LutDataType, LutStore, LutType, LutWarehouse, Matrix3d};

    fn render_heic(input: &[u8], format: Format) -> Option<Prepared> {
        prepare(
            input,
            Job {
                format,
                quality: 85,
                edge: 0,
            },
            || false,
        )
    }

    #[test]
    fn accepts_large_heic_boxes_and_rejects_truncation_and_overruns() {
        let original = include_bytes!("../../../web/src/core/media/bt709.test.heic");
        let large = include_bytes!("../../../web/src/core/media/large-mdat.test.heic");
        let wide = include_bytes!("../../../web/src/core/media/wide-iloc.test.heic");
        let Some(Prepared::Clean(expected)) = render_heic(original, Format::Png) else {
            panic!("expected a cleaned PNG")
        };
        for bytes in [large.as_slice(), wide.as_slice()] {
            let Some(Prepared::Clean(png)) = render_heic(bytes, Format::Png) else {
                panic!("expected a cleaned PNG for the extended header")
            };
            assert_eq!(png, expected);
            let mdat = bytes.windows(4).position(|v| v == b"mdat").unwrap() - 4;
            assert!(render_heic(&bytes[..mdat + 15], Format::Probe).is_none());
            let mut overrun = bytes.to_vec();
            let size = (bytes.len() - mdat + 1) as u64;
            overrun[mdat + 8..mdat + 16].copy_from_slice(&size.to_be_bytes());
            assert!(render_heic(&overrun, Format::Probe).is_none());
        }
    }

    #[cfg(not(target_os = "macos"))]
    #[test]
    fn converts_bt709_heic_grays_to_srgb_without_an_icc_profile() {
        let ramp = include_bytes!("../../../web/src/core/media/bt709.test.heic");
        let Some(Prepared::Clean(bytes)) = render_heic(ramp, Format::Png) else {
            panic!("expected a cleaned PNG")
        };
        let image = image::load_from_memory(&bytes).unwrap().into_rgb8();
        let ffmpeg_srgb = [0, 31, 48, 79, 110, 140, 198, 255];
        for (i, expected) in ffmpeg_srgb.into_iter().enumerate() {
            let rgb = image.get_pixel(16 + i as u32 * 32, 32).0;
            assert!(
                rgb.iter().all(|v| v.abs_diff(expected) <= 1),
                "{rgb:?} should be {expected}"
            );
        }
    }

    #[test]
    fn prepares_all_eight_heic_orientations_and_preserves_alpha() {
        let mut still = *include_bytes!("../../../web/src/core/media/mirror.test.heic");
        let property = |name: &[u8]| still.windows(4).position(|v| v == name).unwrap();
        let rotation = property(b"irot") + 4;
        let mirror_association = property(b"ipma") + 20;
        let mirror = still[mirror_association];
        let corners = [[230, 34, 34], [23, 200, 48], [240, 209, 33], [32, 72, 232]];
        for turns in 0..4 {
            still[rotation] = turns as u8;
            for flipped in [false, true] {
                still[mirror_association] = if flipped { mirror } else { 0 };
                let Prepared::Clean(bytes) = render_heic(&still, Format::Png).unwrap() else {
                    panic!()
                };
                let image = image::load_from_memory(&bytes).unwrap().into_rgba8();
                let (w, h) = if turns % 2 == 0 {
                    (512, 384)
                } else {
                    (384, 512)
                };
                assert_eq!(image.dimensions(), (w, h));
                let mut top = [corners[turns], corners[(turns + 1) % 4]];
                if flipped {
                    top.reverse();
                }
                for (x, expected) in [10, w - 10].into_iter().zip(top) {
                    let rgb = &image.get_pixel(x, 10).0[..3];
                    assert!(
                        rgb.iter().zip(expected).all(|(a, b)| a.abs_diff(b) < 7),
                        "{turns} {flipped} {rgb:?}"
                    );
                }
            }
        }
        let alpha = include_bytes!("../../../web/src/core/media/alpha.test.heic");
        assert!(matches!(
            render_heic(alpha, Format::Jpeg),
            Some(Prepared::Transparent)
        ));
        let pq = include_bytes!("../../../web/src/core/media/pq.test.heic");
        assert!(render_heic(pq, Format::Probe).is_none());
    }

    #[test]
    fn jpeg_checks_alpha_before_scaling_and_uses_the_chosen_quality() {
        let mut image = RgbaImage::from_fn(2048, 512, |x, y| {
            image::Rgba([x as u8, y as u8, (x ^ y) as u8, 255])
        });
        let render = |pixels: &RgbaImage, quality| {
            let mut png = Cursor::new(Vec::new());
            pixels.write_to(&mut png, image::ImageFormat::Png).unwrap();
            let job = serde_json::from_value(
                serde_json::json!({"format":"jpeg", "quality":quality, "edge":1024}),
            )
            .unwrap();
            prepare(png.get_ref(), job, || false).unwrap()
        };
        let mut sizes = Vec::new();
        for quality in [70, 95] {
            let Prepared::Clean(bytes) = render(&image, quality) else {
                panic!("expected JPEG")
            };
            let photo =
                image::load_from_memory_with_format(&bytes, image::ImageFormat::Jpeg).unwrap();
            assert_eq!((photo.width(), photo.height()), (1024, 256));
            sizes.push(bytes.len());
        }
        assert!(sizes[1] > sizes[0]);
        image.get_pixel_mut(1, 1)[3] = 254;
        assert!(matches!(render(&image, 85), Prepared::Transparent));
    }

    #[test]
    fn packs_screenshots_tighter_without_changing_a_pixel() {
        let screenshot = RgbaImage::from_fn(960, 540, |x, y| {
            let letter = ((x / 12) * 7 + (y / 20) * 13) % 23;
            let (column, line) = (x % 12, y % 20);
            if line < 14 && (column == letter % 9 || line == letter % 13) {
                image::Rgba([230, 232, 235, 255])
            } else {
                image::Rgba([16, 18, 20, 255])
            }
        });
        let quick = png(&screenshot, CompressionType::Fast).unwrap();
        let job = serde_json::from_value(serde_json::json!({"format":"png","edge":0,"quality":85}));
        let Some(Prepared::Clean(packed)) = prepare(&quick, job.unwrap(), || false) else {
            panic!("the screenshot was not prepared");
        };
        assert!(
            packed.len() * 10 < quick.len() * 9,
            "{} bytes, {} before",
            packed.len(),
            quick.len()
        );
        assert_eq!(
            image::load_from_memory(&packed).unwrap().into_rgba8(),
            screenshot
        );
    }

    #[test]
    fn refuses_cmyk_profiles_on_decoded_rgba_pixels() {
        let mut profile = ColorProfile::new_srgb();
        profile.color_space = DataColorSpace::Cmyk;
        profile.cicp = None;
        profile.lut_a_to_b_perceptual = Some(LutWarehouse::Lut(LutDataType {
            num_input_channels: 4,
            num_output_channels: 3,
            num_clut_grid_points: 2,
            matrix: Matrix3d::IDENTITY,
            num_input_table_entries: 2,
            num_output_table_entries: 2,
            input_table: LutStore::Store16([0, u16::MAX].repeat(4)),
            clut_table: LutStore::Store16(vec![0; 16 * 3]),
            output_table: LutStore::Store16([0, u16::MAX].repeat(3)),
            lut_type: LutType::Lut16,
        }));
        let mut jpeg = Vec::new();
        let mut encoder = image::codecs::jpeg::JpegEncoder::new(&mut jpeg);
        encoder.set_icc_profile(profile.encode().unwrap()).unwrap();
        encoder
            .write_image(&[255, 0, 0], 1, 1, image::ExtendedColorType::Rgb8)
            .unwrap();
        let job = Job {
            format: Format::Png,
            edge: 0,
            quality: 85,
        };
        assert!(prepare(&jpeg, job, || false).is_none());
    }
}
