use heic_rs::{DecodeOptions, PixelLayout, Transform, context::Context, props::simple::Mirror};
use moxcms::{
    CicpColorPrimaries, CicpProfile, ColorProfile, DataColorSpace, Layout, MatrixCoefficients,
    TransferCharacteristics, TransformOptions,
};

#[cfg(target_arch = "wasm32")]
mod wasm;

fn profile(ctx: &Context<'_>, primary: u32) -> Option<ColorProfile> {
    let signal = match ctx.declared_nclx(primary).ok()? {
        Some(n) => Some(n),
        None => {
            let item = match ctx.grid(primary).ok()? {
                Some((_, tiles)) => *tiles.first()?,
                None => primary,
            };
            let config = ctx.props(item).ok()?.hvcc?;
            heic_rs::hevc::video_signal(&config.parameter_sets())
                .ok()?
                .map(Into::into)
        }
    };
    if signal.is_some_and(|n| !matches!(n.transfer, 1 | 2 | 4 | 5 | 6 | 13)) {
        return None;
    }
    if let Some(icc) = ctx.declared_icc(primary).ok()? {
        let profile = ColorProfile::new_from_slice(icc).ok()?;
        return (profile.color_space == DataColorSpace::Rgb
            && !profile
                .cicp
                .is_some_and(|c| matches!(c.transfer_characteristics as u8, 16 | 18)))
        .then_some(profile);
    }
    let signal = signal.unwrap_or_default();
    let color_primaries = match signal.primaries {
        1 | 2 => CicpColorPrimaries::Bt709,
        9 => CicpColorPrimaries::Bt2020,
        11 => CicpColorPrimaries::Smpte431,
        12 => CicpColorPrimaries::Smpte432,
        _ => return None,
    };
    let transfer_characteristics = TransferCharacteristics::try_from(signal.transfer as u8).ok()?;
    if transfer_characteristics == TransferCharacteristics::Unspecified {
        return Some(match color_primaries {
            CicpColorPrimaries::Bt2020 => ColorProfile::new_bt2020(),
            CicpColorPrimaries::Smpte431 => ColorProfile::new_dci_p3(),
            CicpColorPrimaries::Smpte432 => ColorProfile::new_display_p3(),
            _ => ColorProfile::new_srgb(),
        });
    }
    Some(ColorProfile::new_from_cicp(CicpProfile {
        color_primaries,
        transfer_characteristics,
        matrix_coefficients: MatrixCoefficients::Identity,
        full_range: true,
    }))
}

pub fn decode(bytes: &[u8], width: u32, height: u32) -> Option<Vec<u8>> {
    let ctx = Context::open(bytes).ok()?;
    let primary = ctx.meta.primary;
    let props = ctx.props(primary).ok()?;
    let (w, h) = ctx.coded_size(primary, &props).ok()?;
    if heic_rs::transform::transformed_size(w, h, &props.transforms).ok()? != (width, height) {
        return None;
    }
    let source = profile(&ctx, primary)?;
    let options = DecodeOptions::default()
        .with_layout(PixelLayout::Rgba8)
        .with_max_pixels(Some(50_000_000))
        .with_transforms(false)
        .with_strict(true);
    let mut image = heic_rs::decode(bytes, &options).ok()?;
    for transform in props.transforms {
        image = match transform {
            Transform::Crop(crop) => heic_rs::transform::crop(image, crop).ok()?,
            Transform::Rotate(rotation) => heic_rs::transform::rotate(image, rotation),
            Transform::Mirror(axis) => heic_rs::transform::mirror(
                image,
                match axis {
                    Mirror::LeftRight => Mirror::TopBottom,
                    Mirror::TopBottom => Mirror::LeftRight,
                },
            ),
        };
    }
    if (image.width, image.height) != (width, height) {
        return None;
    }
    let convert = source
        .create_transform_8bit(
            Layout::Rgba,
            &ColorProfile::new_srgb(),
            Layout::Rgba,
            TransformOptions::default(),
        )
        .ok()?;
    let mut stripe = vec![0; 65536];
    for input in image.data.chunks_mut(stripe.len()) {
        let output = &mut stripe[..input.len()];
        convert.transform(input, output).ok()?;
        for (src, dst) in input
            .as_chunks_mut::<4>()
            .0
            .iter_mut()
            .zip(output.as_chunks::<4>().0)
        {
            src[..3].copy_from_slice(&dst[..3]);
        }
    }
    Some(image.data)
}
