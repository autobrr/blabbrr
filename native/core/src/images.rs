use image::{
    DynamicImage, ImageDecoder, ImageEncoder, ImageReader, Limits, RgbaImage,
    codecs::png::PngEncoder, imageops::FilterType,
};
use moxcms::{ColorProfile, Layout, TransformOptions};
use rquickjs::{Context, Function, Object, Runtime, TypedArray};
use serde::Deserialize;
use std::io::Cursor;

#[derive(Debug, Deserialize)]
#[serde(rename_all = "lowercase")]
enum Format {
    Probe,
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
            end: plan.get("end")?,
            raw: (plan.get("width")?, plan.get("height")?),
            output: (plan.get("x")?, plan.get("y")?),
        })
    })
}

pub(crate) enum Prepared {
    Original,
    Clean(Vec<u8>),
}

pub(crate) fn prepare(bytes: &[u8], job: Job, stopped: impl Fn() -> bool) -> Option<Prepared> {
    let plan = inspect(bytes, job.edge).ok()?;
    if matches!(job.format, Format::Probe) {
        return Some(Prepared::Original);
    }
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
    let mut pixels = DynamicImage::from_decoder(decoder).ok()?.into_rgba8();
    if stopped() {
        return None;
    }
    if let Some(icc) = profile {
        let source = ColorProfile::new_from_slice(&icc).ok()?;
        if source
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
    if plan.raw != plan.output {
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
        Format::Webp => webp(pixels, job.quality)?,
        Format::Png => {
            let mut out = Vec::new();
            PngEncoder::new(&mut out)
                .write_image(
                    pixels,
                    pixels.width(),
                    pixels.height(),
                    image::ExtendedColorType::Rgba8,
                )
                .ok()?;
            out
        }
    };
    Some(Prepared::Clean(bytes))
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
