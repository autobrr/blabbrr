#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRATCH="${BLABBRR_HEIC_SCRATCH:-$HOME/.cache/agent-scratch/blabbrr-uploads/heic}"
FIX="$SCRATCH/fixtures"
REF="$SCRATCH/refs"
SRC="$SCRATCH/src"
BIN="$SCRATCH/target/release/blabbrr-heic-proof"

mkdir -p "$FIX" "$REF" "$SRC"

if [[ ! -x "$BIN" ]]; then
  CARGO_TARGET_DIR="$SCRATCH/target" cargo build --release --manifest-path "$SCRIPT_DIR/rust/Cargo.toml"
fi

echo "==> Generating ICC profiles..."
"$BIN" write-p3-icc "$SRC/display_p3.icc"
"$BIN" write-srgb-icc "$SRC/srgb.icc"

echo "==> Generating deterministic asymmetric source patterns..."
# 512x384 asymmetric chart (distinct 4 quadrants + directional F + gradient + color patches)
magick -size 512x384 xc:'#202428' \
  -fill '#e62222' -draw 'rectangle 0,0 160,120' \
  -fill '#18c830' -draw 'rectangle 352,0 511,120' \
  -fill '#2048e8' -draw 'rectangle 0,264 160,383' \
  -fill '#f0d020' -draw 'rectangle 352,264 511,383' \
  -fill '#ffffff' -draw 'rectangle 180,60 220,300' \
  -fill '#ffffff' -draw 'rectangle 220,60 340,95' \
  -fill '#ffffff' -draw 'rectangle 220,155 310,185' \
  -fill '#d88858' -draw 'rectangle 170,220 260,290' \
  -fill '#58b8c8' -draw 'rectangle 265,220 345,290' \
  -colorspace sRGB -depth 8 PNG24:"$SRC/chart_512x384.png"

# 2048x1536 tiled-photo-sized pattern (4x3 grid of 512x512 tiles)
magick "$SRC/chart_512x384.png" -resize 2048x1536! -colorspace sRGB -depth 8 PNG24:"$SRC/chart_2048x1536.png"

# Display P3 saturated color chart (out-of-sRGB-like saturated P3 patches + midtones that shift measurably into sRGB)
magick -size 1024x768 xc:'#303030' \
  -fill 'rgb(255,0,0)' -draw 'rectangle 32,32 280,240' \
  -fill 'rgb(220,50,40)' -draw 'rectangle 300,32 548,240' \
  -fill 'rgb(0,255,0)' -draw 'rectangle 568,32 816,240' \
  -fill 'rgb(40,210,60)' -draw 'rectangle 32,260 280,468' \
  -fill 'rgb(0,80,255)' -draw 'rectangle 300,260 548,468' \
  -fill 'rgb(210,160,40)' -draw 'rectangle 568,260 816,468' \
  -fill 'rgb(180,180,180)' -draw 'rectangle 32,488 816,720' \
  -depth 8 PNG24:"$SRC/p3_raw.png"
magick "$SRC/p3_raw.png" -set profile "$SRC/display_p3.icc" PNG24:"$SRC/p3_tagged.png"

# Semi-transparent alpha chart (512x384)
magick -size 512x384 xc:none \
  -fill 'rgba(230,30,30,1.0)' -draw 'rectangle 20,20 220,170' \
  -fill 'rgba(20,190,40,0.65)' -draw 'rectangle 160,90 380,270' \
  -fill 'rgba(30,70,235,0.35)' -draw 'rectangle 260,180 490,360' \
  -depth 8 PNG32:"$SRC/alpha_512x384.png"

# Base Display P3 + Alpha (for crafting Apple HDR gain-map auxiliary item)
magick "$SRC/p3_raw.png" -alpha set -channel A -evaluate set 85% +channel -set profile "$SRC/display_p3.icc" PNG32:"$SRC/p3_with_aux.png"

# 16-bit HDR PQ (ST 2084) and HLG BT.2020 synthetic charts (with 10, 100, 203, 500, 1000, 4000 nit bars + color patches)
python3 - "$SRC" <<'PY'
import math, struct, sys, zlib, os

src_dir = sys.argv[1]
W, H = 512, 384

def pq_oetf(nits):
    m1 = 2610.0 / 16384.0
    m2 = 2523.0 / 32.0
    c1 = 3424.0 / 4096.0
    c2 = 2413.0 / 128.0
    c3 = 2392.0 / 128.0
    y = max(0.0, min(1.0, nits / 10000.0)) ** m1
    return ((c1 + c2 * y) / (1.0 + c3 * y)) ** m2

def hlg_oetf(scene):
    a = 0.17883277
    b = 1.0 - 4.0 * a
    c = 0.5 - a * math.log(4.0 * a)
    e = max(0.0, min(1.0, scene))
    if e <= 1.0 / 12.0:
        return math.sqrt(3.0 * e)
    return a * math.log(12.0 * e - b) + c

def write_png16(path, rows):
    raw = bytearray()
    for row in rows:
        raw.append(0)
        raw.extend(row)
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)
    ihdr = struct.pack(">IIBBBBB", W, H, 16, 2, 0, 0, 0)
    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", zlib.compress(bytes(raw), 6)) + chunk(b"IEND", b"")
    with open(path, "wb") as f:
        f.write(png)

# PQ bars: top half = luminance ramp (10, 50, 100, 203, 500, 1000, 2000, 4000 nits)
# bottom half = midtone colors at 150 nits (red, green, blue, skin-like warm)
pq_nits = [10, 50, 100, 203, 500, 1000, 2000, 4000]
pq_rows = []
for y in range(H):
    row = bytearray()
    for x in range(W):
        if y < H // 2:
            n = pq_nits[min(7, x * 8 // W)]
            v = int(round(pq_oetf(n) * 65535))
            r, g, b = v, v, v
        else:
            band = x * 4 // W
            if band == 0:
                r, g, b = pq_oetf(180), pq_oetf(30), pq_oetf(20)
            elif band == 1:
                r, g, b = pq_oetf(30), pq_oetf(170), pq_oetf(40)
            elif band == 2:
                r, g, b = pq_oetf(25), pq_oetf(60), pq_oetf(190)
            else:
                r, g, b = pq_oetf(160), pq_oetf(110), pq_oetf(75)
            r, g, b = int(round(r * 65535)), int(round(g * 65535)), int(round(b * 65535))
        row.extend(struct.pack(">HHH", r, g, b))
    pq_rows.append(bytes(row))
write_png16(os.path.join(src_dir, "hdr_pq_16bit.png"), pq_rows)

# HLG bars: top half = scene linear ramp (0.01 .. 1.0), bottom half = midtone colors
hlg_vals = [0.01, 0.04, 0.08, 0.16, 0.25, 0.45, 0.72, 1.0]
hlg_rows = []
for y in range(H):
    row = bytearray()
    for x in range(W):
        if y < H // 2:
            v = int(round(hlg_oetf(hlg_vals[min(7, x * 8 // W)]) * 65535))
            r, g, b = v, v, v
        else:
            band = x * 4 // W
            if band == 0:
                r, g, b = hlg_oetf(0.22), hlg_oetf(0.04), hlg_oetf(0.03)
            elif band == 1:
                r, g, b = hlg_oetf(0.04), hlg_oetf(0.20), hlg_oetf(0.05)
            elif band == 2:
                r, g, b = hlg_oetf(0.03), hlg_oetf(0.07), hlg_oetf(0.22)
            else:
                r, g, b = hlg_oetf(0.18), hlg_oetf(0.12), hlg_oetf(0.08)
            r, g, b = int(round(r * 65535)), int(round(g * 65535)), int(round(b * 65535))
        row.extend(struct.pack(">HHH", r, g, b))
    hlg_rows.append(bytes(row))
write_png16(os.path.join(src_dir, "hdr_hlg_16bit.png"), hlg_rows)
PY

echo "==> Encoding synthetic HEIC corpus with libheif (heif-enc)..."
# 1. Tiled SDR sRGB 2048x1536
heif-enc -q 95 --cut-tiles 512 "$SRC/chart_2048x1536.png" -o "$FIX/sdr_srgb_tiled_2048x1536.heic"

# 2. All 8 orientations (irot + imir)
heif-enc -q 95 "$SRC/chart_512x384.png" -o "$FIX/orient_rot0.heic"
heif-enc -q 95 --rotate-cw 90 "$SRC/chart_512x384.png" -o "$FIX/orient_rot90.heic"
heif-enc -q 95 --rotate-cw 180 "$SRC/chart_512x384.png" -o "$FIX/orient_rot180.heic"
heif-enc -q 95 --rotate-cw 270 "$SRC/chart_512x384.png" -o "$FIX/orient_rot270.heic"
heif-enc -q 95 --flip-h "$SRC/chart_512x384.png" -o "$FIX/orient_fliph.heic"
heif-enc -q 95 --flip-v "$SRC/chart_512x384.png" -o "$FIX/orient_flipv.heic"
heif-enc -q 95 --rotate-cw 90 --flip-h "$SRC/chart_512x384.png" -o "$FIX/orient_rot90_fliph.heic"
heif-enc -q 95 --rotate-cw 270 --flip-h "$SRC/chart_512x384.png" -o "$FIX/orient_rot270_fliph.heic"

# 3. Orientation + EXIF Orientation=6 conflict + rich identifying metadata (EXIF GPS/camera + XMP + thumbnail + Display P3 ICC)
magick "$SRC/chart_512x384.png" -quality 95 "$SRC/chart_512x384.jpg"
magick "$SRC/p3_tagged.png" -quality 95 "$SRC/p3_tagged.jpg"
python3 - "$SRC" <<'PY'
import struct, sys, os
src = sys.argv[1]

def build_exif_app1():
    make = b"Apple\x00"
    model = b"iPhone 16 Pro\x00"
    dt = b"2026:12:17 10:00:00\x00"
    sw = b"SECRET_MAKER_NOTE 37.3349\x00"
    header = b"II" + struct.pack("<HI", 42, 8)
    # 5 entries in IFD0
    off = 8 + 2 + 5 * 12 + 4
    off_make = off; off += len(make)
    off_model = off; off += len(model)
    off_dt = off; off += len(dt)
    off_sw = off; off += len(sw)
    ifd = struct.pack("<H", 5)
    ifd += struct.pack("<HHII", 0x010F, 2, len(make), off_make)
    ifd += struct.pack("<HHII", 0x0110, 2, len(model), off_model)
    ifd += struct.pack("<HHII", 0x0112, 3, 1, 6) # Orientation = 6 (90 CW)
    ifd += struct.pack("<HHII", 0x0131, 2, len(sw), off_sw)
    ifd += struct.pack("<HHII", 0x0132, 2, len(dt), off_dt)
    ifd += struct.pack("<I", 0)
    payload = b"Exif\x00\x00" + header + ifd + make + model + dt + sw
    return b"\xff\xe1" + struct.pack(">H", len(payload) + 2) + payload

def build_xmp_app1():
    xmp = b'''<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:exif="http://ns.adobe.com/exif/1.0/"><dc:creator><rdf:Seq><rdf:li>Test Person</rdf:li></rdf:Seq></dc:creator><exif:GPSLatitude>37,20.094N</exif:GPSLatitude></rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>'''
    payload = b"http://ns.adobe.com/xap/1.0/\x00" + xmp
    return b"\xff\xe1" + struct.pack(">H", len(payload) + 2) + payload

for name_in, name_out in [
    ("chart_512x384.jpg", "chart_with_exif.jpg"),
    ("p3_tagged.jpg", "p3_with_meta.jpg"),
]:
    data = open(os.path.join(src, name_in), "rb").read()
    assert data[:2] == b"\xff\xd8"
    out = data[:2] + build_exif_app1() + build_xmp_app1() + data[2:]
    open(os.path.join(src, name_out), "wb").write(out)
PY

# Note: heif-enc reads EXIF orientation from JPEG and turns it into irot while storing EXIF item!
heif-enc -q 95 "$SRC/chart_with_exif.jpg" -o "$FIX/orient_rot90_with_exif.heic"
heif-enc -q 95 --thumb 160 --cut-tiles 512 "$SRC/p3_with_meta.jpg" -o "$FIX/metadata_loaded.heic"

# 4. Wide gamut Display P3 (ICC only, two colr boxes iPhone-style, nclx-only)
heif-enc -q 95 --cut-tiles 512 "$SRC/p3_tagged.png" -o "$FIX/p3_icc_tiled.heic"
heif-enc -q 95 --cut-tiles 512 --enable-two-colr-boxes --colour_primaries 12 --transfer_characteristic 13 --matrix_coefficients 6 --full_range_flag 1 "$SRC/p3_tagged.png" -o "$FIX/p3_two_colr_iphone_style.heic"
heif-enc -q 95 --cut-tiles 512 --colour_primaries 12 --transfer_characteristic 13 --matrix_coefficients 6 --full_range_flag 1 "$SRC/p3_raw.png" -o "$FIX/p3_nclx_only_tiled.heic"

# 5. Alpha & base for Apple HDR gain-map aux
heif-enc -q 95 "$SRC/alpha_512x384.png" -o "$FIX/alpha_semitransparent.heic"
heif-enc -q 95 "$SRC/p3_with_aux.png" -o "$FIX/base_p3_with_aux.heic"

# 6. 10-bit HDR PQ and HLG BT.2020
heif-enc -b 10 -q 95 --colour_primaries 9 --transfer_characteristic 16 --matrix_coefficients 9 --full_range_flag 1 "$SRC/hdr_pq_16bit.png" -o "$FIX/hdr_10bit_pq_bt2020.heic"
heif-enc -b 10 -q 95 --colour_primaries 9 --transfer_characteristic 18 --matrix_coefficients 9 --full_range_flag 1 "$SRC/hdr_hlg_16bit.png" -o "$FIX/hdr_10bit_hlg_bt2020.heic"

# 7. Scale fixtures: 12 MP (4032x3024), 24 MP (5712x4284), 48 MP (8064x6048) tiled 512x512 (iPhone grid!)
echo "==> Encoding 12 MP, 24 MP, and 48 MP tiled HEICs (512x512 tiles)..."
magick "$SRC/chart_512x384.png" -resize 4032x3024! -colorspace sRGB -depth 8 PNG24:"$SRC/photo_12mp.png"
magick "$SRC/chart_512x384.png" -resize 5712x4284! -colorspace sRGB -depth 8 PNG24:"$SRC/photo_24mp.png"
magick "$SRC/chart_512x384.png" -resize 8064x6048! -colorspace sRGB -depth 8 PNG24:"$SRC/photo_48mp.png"
heif-enc -q 82 --cut-tiles 512 "$SRC/photo_12mp.png" -o "$FIX/photo_12mp_4032x3024.heic"
heif-enc -q 82 --cut-tiles 512 "$SRC/photo_24mp.png" -o "$FIX/photo_24mp_5712x4284.heic"
heif-enc -q 82 --cut-tiles 512 "$SRC/photo_48mp.png" -o "$FIX/photo_48mp_8064x6048.heic"

# 8. Refusal fixtures: sequence, mini, mislabeled AVIF, mislabeled JPEG
magick -size 128x96 xc:red "$SRC/seq1.png"
magick -size 128x96 xc:blue "$SRC/seq2.png"
magick -size 128x96 xc:green "$SRC/seq3.png"
heif-enc --sequence -q 85 "$SRC/seq1.png" "$SRC/seq2.png" "$SRC/seq3.png" -o "$FIX/sequence_animated.heic"
heif-enc --mini -q 90 "$SRC/chart_512x384.png" -o "$FIX/mini_compact.heic"
heif-enc -A -q 85 "$SRC/chart_512x384.png" -o "$FIX/mislabeled_avif.heic"
cp "$SRC/chart_512x384.jpg" "$FIX/mislabeled_jpeg.heic"

# 9. Crafted ISOBMFF edge fixtures (clap, clap+rot90, Apple gain-map auxC, ispe bomb, grid tile bomb, bad clap, truncated, garbage)
"$BIN" make-edge-fixtures "$FIX"

echo "==> Decoding independent reference PNGs via libheif (heif-convert) + ImageMagick LCMS2 + FFmpeg..."
for f in \
  sdr_srgb_tiled_2048x1536 \
  orient_rot0 orient_rot90 orient_rot180 orient_rot270 \
  orient_fliph orient_flipv orient_rot90_fliph orient_rot270_fliph \
  orient_rot90_with_exif \
  crop_clap crop_clap_rot90 \
  alpha_semitransparent \
  photo_12mp_4032x3024 photo_24mp_5712x4284 photo_48mp_8064x6048
do
  heif-convert "$FIX/$f.heic" "$REF/$f.ref.png" >/dev/null
done

# Wide-gamut Display P3 references: decode with libheif -> convert Display P3 -> sRGB via ImageMagick/LCMS2
for f in p3_icc_tiled p3_two_colr_iphone_style metadata_loaded hdr_sdr_primary_gainmap; do
  heif-convert "$FIX/$f.heic" "$SRC/$f.decoded.png" >/dev/null
  magick "$SRC/$f.decoded.png" -profile "$SRC/display_p3.icc" -profile "$SRC/srgb.icc" -strip PNG32:"$REF/$f.srgb.ref.png"
done
# nclx-only P3: heif-convert writes PNG without ICC, so assign Display P3 then transform to sRGB with LCMS2
heif-convert "$FIX/p3_nclx_only_tiled.heic" "$SRC/p3_nclx_only_tiled.decoded.png" >/dev/null
magick "$SRC/p3_nclx_only_tiled.decoded.png" -set profile "$SRC/display_p3.icc" -profile "$SRC/srgb.icc" -strip PNG32:"$REF/p3_nclx_only_tiled.srgb.ref.png"

# HDR 10-bit PQ & HLG references: decode 16-bit PNG via libheif, then independent FFmpeg zscale+tonemap -> sRGB SDR!
heif-convert "$FIX/hdr_10bit_pq_bt2020.heic" "$SRC/hdr_pq_decoded16.png" >/dev/null
ffmpeg -y -hide_banner -loglevel error \
  -i "$SRC/hdr_pq_decoded16.png" \
  -vf "format=gbrp16le,zscale=pin=bt2020:tin=smpte2084:min=gbr:rin=full:p=bt2020:t=linear:m=gbr:r=full:npl=203,format=gbrpf32le,tonemap=tonemap=mobius:desat=0,zscale=p=bt709:t=iec61966-2-1:m=gbr:r=full,format=rgba" \
  "$REF/hdr_10bit_pq_bt2020.sdr.ref.png"

heif-convert "$FIX/hdr_10bit_hlg_bt2020.heic" "$SRC/hdr_hlg_decoded16.png" >/dev/null
ffmpeg -y -hide_banner -loglevel error \
  -i "$SRC/hdr_hlg_decoded16.png" \
  -vf "format=gbrp16le,zscale=pin=bt2020:tin=arib-std-b67:min=gbr:rin=full:p=bt2020:t=linear:m=gbr:r=full:npl=203,format=gbrpf32le,tonemap=tonemap=mobius:desat=0,zscale=p=bt709:t=iec61966-2-1:m=gbr:r=full,format=rgba" \
  "$REF/hdr_10bit_hlg_bt2020.sdr.ref.png"

echo "==> Done! Generated fixtures:"
ls -lh "$FIX"
