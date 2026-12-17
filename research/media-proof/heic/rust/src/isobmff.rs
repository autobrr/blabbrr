//! Minimal ISOBMFF box patchers for crafting reproducible synthetic HEIC
//! edge-case fixtures (clean aperture `clap`, Apple HDR gain-map `auxC`,
//! EXIF/XMP metadata, `ispe` dimension bomb, grid tile bomb, malformed `clap`).

/// Locate a 4-byte box type within `data` starting at `start..end`, returning
/// `(box_start, box_end, header_len)` for top-level or container children.
pub fn find_child_box(data: &[u8], start: usize, end: usize, target: &[u8; 4]) -> Option<(usize, usize, usize)> {
    let mut pos = start;
    while pos + 8 <= end {
        let size32 = u32::from_be_bytes(data[pos..pos + 4].try_into().ok()?) as usize;
        let kind = &data[pos + 4..pos + 8];
        let (size, hdr) = if size32 == 1 {
            if pos + 16 > end {
                return None;
            }
            let s64 = u64::from_be_bytes(data[pos + 8..pos + 16].try_into().ok()?) as usize;
            (s64, 16)
        } else if size32 == 0 {
            (end - pos, 8)
        } else {
            (size32, 8)
        };
        if size < hdr || pos + size > end {
            return None;
        }
        if kind == target {
            return Some((pos, pos + size, hdr));
        }
        pos += size;
    }
    None
}

/// Iterate top-level box types in a file without allocating.
pub fn top_level_boxes(data: &[u8]) -> Result<Vec<([u8; 4], usize, usize)>, String> {
    let mut out = Vec::new();
    let mut pos = 0usize;
    while pos + 8 <= data.len() {
        let size32 = u32::from_be_bytes(data[pos..pos + 4].try_into().unwrap()) as usize;
        let kind: [u8; 4] = data[pos + 4..pos + 8].try_into().unwrap();
        let (size, hdr) = if size32 == 1 {
            if pos + 16 > data.len() {
                return Err("truncated 64-bit box header".into());
            }
            let s64 = u64::from_be_bytes(data[pos + 8..pos + 16].try_into().unwrap()) as usize;
            (s64, 16)
        } else if size32 == 0 {
            (data.len() - pos, 8)
        } else {
            (size32, 8)
        };
        if size < hdr || pos + size > data.len() {
            return Err(format!("invalid box size {size} at offset {pos}"));
        }
        out.push((kind, pos, pos + size));
        pos += size;
    }
    Ok(out)
}

/// Extract major and compatible brands from `ftyp` directly.
pub fn read_ftyp_brands(data: &[u8]) -> Result<([u8; 4], Vec<[u8; 4]>), String> {
    let boxes = top_level_boxes(data)?;
    let (_, start, end) = boxes
        .into_iter()
        .find(|(k, _, _)| k == b"ftyp")
        .ok_or_else(|| "missing ftyp box".to_string())?;
    if end - start < 16 {
        return Err("truncated ftyp box".into());
    }
    let major: [u8; 4] = data[start + 8..start + 12].try_into().unwrap();
    let mut compat = Vec::new();
    let mut p = start + 16;
    while p + 4 <= end {
        compat.push(data[p..p + 4].try_into().unwrap());
        p += 4;
    }
    Ok((major, compat))
}

fn write_u32_be(buf: &mut [u8], offset: usize, val: u32) {
    buf[offset..offset + 4].copy_from_slice(&val.to_be_bytes());
}

/// Shift all `iloc` base_offset / extent_offset values that point at or past `threshold`
/// by `delta` (signed), for files emitted by `heif-enc` (version 0/1/2, construction_method 0).
fn shift_iloc_offsets(data: &mut [u8], meta_start: usize, meta_end: usize, threshold: usize, delta: isize) -> Result<(), String> {
    let (iloc_start, iloc_end, iloc_hdr) =
        find_child_box(data, meta_start + 12, meta_end, b"iloc")
            .ok_or_else(|| "missing iloc".to_string())?;
    let mut p = iloc_start + iloc_hdr;
    let version = data[p];
    p += 4; // version + flags
    let sizes1 = data[p];
    let sizes2 = data[p + 1];
    p += 2;
    let offset_size = (sizes1 >> 4) as usize;
    let length_size = (sizes1 & 0x0F) as usize;
    let base_offset_size = (sizes2 >> 4) as usize;
    let index_size = if version == 1 || version == 2 {
        (sizes2 & 0x0F) as usize
    } else {
        0
    };
    let item_count = if version < 2 {
        let c = u16::from_be_bytes(data[p..p + 2].try_into().unwrap()) as usize;
        p += 2;
        c
    } else {
        let c = u32::from_be_bytes(data[p..p + 4].try_into().unwrap()) as usize;
        p += 4;
        c
    };

    for _ in 0..item_count {
        p += if version < 2 { 2 } else { 4 }; // item_ID
        let construction_method = if version == 1 || version == 2 {
            let cm = data[p + 1] & 0x0F;
            p += 2;
            cm
        } else {
            0
        };
        p += 2; // data_reference_index
        let base_off = read_uint(&data[p..p + base_offset_size]);
        let base_pos = p;
        p += base_offset_size;
        let extent_count = u16::from_be_bytes(data[p..p + 2].try_into().unwrap()) as usize;
        p += 2;

        if construction_method == 0 && base_offset_size > 0 && base_off >= threshold as u64 {
            write_uint(&mut data[base_pos..base_pos + base_offset_size], (base_off as isize + delta) as u64);
        }

        for _ in 0..extent_count {
            p += index_size;
            let ext_pos = p;
            let ext_off = read_uint(&data[p..p + offset_size]);
            if construction_method == 0 && base_offset_size == 0 && offset_size > 0 && ext_off >= threshold as u64 {
                write_uint(&mut data[ext_pos..ext_pos + offset_size], (ext_off as isize + delta) as u64);
            }
            p += offset_size + length_size;
        }
    }
    if p > iloc_end {
        return Err("iloc parse overran box".into());
    }
    Ok(())
}

fn read_uint(slice: &[u8]) -> u64 {
    let mut v = 0u64;
    for &b in slice {
        v = (v << 8) | u64::from(b);
    }
    v
}

fn write_uint(slice: &mut [u8], mut val: u64) {
    for b in slice.iter_mut().rev() {
        *b = (val & 0xFF) as u8;
        val >>= 8;
    }
}

/// Build a valid `clap` box.
pub fn make_clap_box(
    width_n: u32,
    width_d: u32,
    height_n: u32,
    height_d: u32,
    hoff_n: i32,
    hoff_d: u32,
    voff_n: i32,
    voff_d: u32,
) -> Vec<u8> {
    let mut b = Vec::with_capacity(40);
    b.extend_from_slice(&40u32.to_be_bytes());
    b.extend_from_slice(b"clap");
    b.extend_from_slice(&width_n.to_be_bytes());
    b.extend_from_slice(&width_d.to_be_bytes());
    b.extend_from_slice(&height_n.to_be_bytes());
    b.extend_from_slice(&height_d.to_be_bytes());
    b.extend_from_slice(&(hoff_n as u32).to_be_bytes());
    b.extend_from_slice(&hoff_d.to_be_bytes());
    b.extend_from_slice(&(voff_n as u32).to_be_bytes());
    b.extend_from_slice(&voff_d.to_be_bytes());
    b
}

/// Inject a `clap` property into `ipco` and associate it with `item_id` in `ipma`
/// (either at the front of its association list or at the end, to test `ipma` order!).
pub fn inject_clap(
    src: &[u8],
    item_id: u32,
    clap_box: &[u8],
    prepend_in_ipma: bool,
) -> Result<Vec<u8>, String> {
    let (meta_start, meta_end, meta_hdr) =
        find_child_box(src, 0, src.len(), b"meta").ok_or("missing meta")?;
    let meta_body = meta_start + meta_hdr + 4;
    let (iprp_start, iprp_end, iprp_hdr) =
        find_child_box(src, meta_body, meta_end, b"iprp").ok_or("missing iprp")?;
    let (ipco_start, ipco_end, ipco_hdr) =
        find_child_box(src, iprp_start + iprp_hdr, iprp_end, b"ipco").ok_or("missing ipco")?;
    let (ipma_start, _ipma_end, ipma_hdr) =
        find_child_box(src, iprp_start + iprp_hdr, iprp_end, b"ipma").ok_or("missing ipma")?;

    // Count existing properties in ipco to get the 1-based index of our new clap box.
    let mut prop_count = 0usize;
    let mut p = ipco_start + ipco_hdr;
    while p + 8 <= ipco_end {
        let s = u32::from_be_bytes(src[p..p + 4].try_into().unwrap()) as usize;
        if s < 8 || p + s > ipco_end {
            return Err("malformed ipco child".into());
        }
        prop_count += 1;
        p += s;
    }
    let new_prop_idx = (prop_count + 1) as u8;
    if new_prop_idx >= 127 {
        return Err("too many properties in ipco".into());
    }

    // Rebuild ipma adding `essential=1 | new_prop_idx` to `item_id`.
    let ipma_ver = src[ipma_start + ipma_hdr];
    let ipma_flags = u32::from_be_bytes([
        0,
        src[ipma_start + ipma_hdr + 1],
        src[ipma_start + ipma_hdr + 2],
        src[ipma_start + ipma_hdr + 3],
    ]);
    if ipma_flags & 1 != 0 {
        return Err("15-bit ipma property index not supported in patcher".into());
    }
    let mut ipma_body = Vec::new();
    let mut q = ipma_start + ipma_hdr + 4;
    let entry_count = u32::from_be_bytes(src[q..q + 4].try_into().unwrap());
    ipma_body.extend_from_slice(&src[ipma_start + ipma_hdr..q + 4]);
    q += 4;
    let mut found = false;
    for _ in 0..entry_count {
        let id = if ipma_ver < 1 {
            let v = u16::from_be_bytes(src[q..q + 2].try_into().unwrap()) as u32;
            ipma_body.extend_from_slice(&src[q..q + 2]);
            q += 2;
            v
        } else {
            let v = u32::from_be_bytes(src[q..q + 4].try_into().unwrap());
            ipma_body.extend_from_slice(&src[q..q + 4]);
            q += 4;
            v
        };
        let assoc_count = src[q] as usize;
        q += 1;
        let assocs = &src[q..q + assoc_count];
        q += assoc_count;
        if id == item_id {
            found = true;
            ipma_body.push((assoc_count + 1) as u8);
            let entry = 0x80u8 | new_prop_idx;
            if prepend_in_ipma {
                ipma_body.push(entry);
                ipma_body.extend_from_slice(assocs);
            } else {
                ipma_body.extend_from_slice(assocs);
                ipma_body.push(entry);
            }
        } else {
            ipma_body.push(assoc_count as u8);
            ipma_body.extend_from_slice(assocs);
        }
    }
    if !found {
        return Err(format!("item {item_id} not found in ipma"));
    }

    let mut new_ipma = Vec::with_capacity(8 + ipma_body.len());
    new_ipma.extend_from_slice(&((8 + ipma_body.len()) as u32).to_be_bytes());
    new_ipma.extend_from_slice(b"ipma");
    new_ipma.extend_from_slice(&ipma_body);

    let mut new_ipco = Vec::with_capacity((ipco_end - ipco_start) + clap_box.len());
    let new_ipco_size = (ipco_end - ipco_start) + clap_box.len();
    new_ipco.extend_from_slice(&(new_ipco_size as u32).to_be_bytes());
    new_ipco.extend_from_slice(&src[ipco_start + 4..ipco_end]);
    new_ipco.extend_from_slice(clap_box);

    // Reconstruct iprp preserving any other children.
    let mut new_iprp_children = Vec::new();
    let mut r = iprp_start + iprp_hdr;
    while r < iprp_end {
        let s = u32::from_be_bytes(src[r..r + 4].try_into().unwrap()) as usize;
        let k = &src[r + 4..r + 8];
        if k == b"ipco" {
            new_iprp_children.extend_from_slice(&new_ipco);
        } else if k == b"ipma" {
            new_iprp_children.extend_from_slice(&new_ipma);
        } else {
            new_iprp_children.extend_from_slice(&src[r..r + s]);
        }
        r += s;
    }
    let mut new_iprp = Vec::with_capacity(8 + new_iprp_children.len());
    new_iprp.extend_from_slice(&((8 + new_iprp_children.len()) as u32).to_be_bytes());
    new_iprp.extend_from_slice(b"iprp");
    new_iprp.extend_from_slice(&new_iprp_children);

    let delta = new_iprp.len() as isize - (iprp_end - iprp_start) as isize;
    let new_meta_size = ((meta_end - meta_start) as isize + delta) as usize;

    let mut out = Vec::with_capacity((src.len() as isize + delta) as usize);
    out.extend_from_slice(&src[..meta_start]);
    out.extend_from_slice(&(new_meta_size as u32).to_be_bytes());
    out.extend_from_slice(&src[meta_start + 4..iprp_start]);
    out.extend_from_slice(&new_iprp);
    out.extend_from_slice(&src[iprp_end..]);

    shift_iloc_offsets(&mut out, meta_start, meta_start + new_meta_size, meta_end, delta)?;
    Ok(out)
}

/// Patch the first `ispe` box (or nth `ispe` box, 0-based) in `ipco` to `(width, height)`.
pub fn patch_ispe(src: &[u8], nth: usize, width: u32, height: u32) -> Result<Vec<u8>, String> {
    let (meta_start, meta_end, meta_hdr) =
        find_child_box(src, 0, src.len(), b"meta").ok_or("missing meta")?;
    let (iprp_start, iprp_end, iprp_hdr) =
        find_child_box(src, meta_start + meta_hdr + 4, meta_end, b"iprp").ok_or("missing iprp")?;
    let (ipco_start, ipco_end, ipco_hdr) =
        find_child_box(src, iprp_start + iprp_hdr, iprp_end, b"ipco").ok_or("missing ipco")?;

    let mut out = src.to_vec();
    let mut p = ipco_start + ipco_hdr;
    let mut seen = 0usize;
    while p + 8 <= ipco_end {
        let s = u32::from_be_bytes(src[p..p + 4].try_into().unwrap()) as usize;
        if &src[p + 4..p + 8] == b"ispe" {
            if seen == nth {
                write_u32_be(&mut out, p + 12, width);
                write_u32_be(&mut out, p + 16, height);
                return Ok(out);
            }
            seen += 1;
        }
        p += s;
    }
    Err(format!("ispe #{nth} not found"))
}

/// Replace an `auxC` URN (e.g. alpha -> Apple HDR gain map) and update parent box sizes + `iloc`.
pub fn replace_auxc_urn(src: &[u8], new_urn: &str) -> Result<Vec<u8>, String> {
    let (meta_start, meta_end, meta_hdr) =
        find_child_box(src, 0, src.len(), b"meta").ok_or("missing meta")?;
    let (iprp_start, iprp_end, iprp_hdr) =
        find_child_box(src, meta_start + meta_hdr + 4, meta_end, b"iprp").ok_or("missing iprp")?;
    let (ipco_start, ipco_end, ipco_hdr) =
        find_child_box(src, iprp_start + iprp_hdr, iprp_end, b"ipco").ok_or("missing ipco")?;
    let (auxc_start, auxc_end, _auxc_hdr) =
        find_child_box(src, ipco_start + ipco_hdr, ipco_end, b"auxC").ok_or("missing auxC")?;

    let mut new_auxc = Vec::new();
    let payload_len = 4 + new_urn.len() + 1;
    new_auxc.extend_from_slice(&((8 + payload_len) as u32).to_be_bytes());
    new_auxc.extend_from_slice(b"auxC");
    new_auxc.extend_from_slice(&0u32.to_be_bytes()); // version + flags
    new_auxc.extend_from_slice(new_urn.as_bytes());
    new_auxc.push(0);

    let delta = new_auxc.len() as isize - (auxc_end - auxc_start) as isize;
    let new_ipco_size = ((ipco_end - ipco_start) as isize + delta) as usize;
    let new_iprp_size = ((iprp_end - iprp_start) as isize + delta) as usize;
    let new_meta_size = ((meta_end - meta_start) as isize + delta) as usize;

    let mut out = Vec::with_capacity((src.len() as isize + delta) as usize);
    out.extend_from_slice(&src[..auxc_start]);
    out.extend_from_slice(&new_auxc);
    out.extend_from_slice(&src[auxc_end..]);

    write_u32_be(&mut out, ipco_start, new_ipco_size as u32);
    write_u32_be(&mut out, iprp_start, new_iprp_size as u32);
    write_u32_be(&mut out, meta_start, new_meta_size as u32);
    shift_iloc_offsets(&mut out, meta_start, meta_start + new_meta_size, meta_end, delta)?;
    Ok(out)
}
