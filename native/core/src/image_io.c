#include <CoreGraphics/CoreGraphics.h>
#include <ImageIO/ImageIO.h>
#include <stdbool.h>

bool blabbrr_decode_heic(const uint8_t *bytes, size_t length, uint32_t width,
                         uint32_t height, uint8_t *rgba) {
    CFDataRef data = CFDataCreateWithBytesNoCopy(NULL, bytes, length, kCFAllocatorNull);
    if (!data) return false;
    CGImageSourceRef source = CGImageSourceCreateWithData(data, NULL);
    CFRelease(data);
    if (!source) return false;
    bool ok = false;
    CGImageRef image = NULL;
    if (CGImageSourceGetCount(source) != 1) goto done;

    int edge = width > height ? width : height;
    CFNumberRef max = CFNumberCreate(NULL, kCFNumberIntType, &edge);
    if (!max) goto done;
    CFMutableDictionaryRef options = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    if (options) {
        CFDictionarySetValue(options, kCGImageSourceCreateThumbnailFromImageAlways, kCFBooleanTrue);
        CFDictionarySetValue(options, kCGImageSourceCreateThumbnailWithTransform, kCFBooleanTrue);
        CFDictionarySetValue(options, kCGImageSourceThumbnailMaxPixelSize, max);
        CFDictionarySetValue(options, kCGImageSourceShouldCacheImmediately, kCFBooleanTrue);
        CFDictionarySetValue(options, kCGImageSourceShouldAllowFloat, kCFBooleanFalse);
        if (__builtin_available(macOS 15.0, *)) {
            CFDictionarySetValue(options, kCGImageSourceDecodeRequest, kCGImageSourceDecodeToSDR);
        }
        image = CGImageSourceCreateThumbnailAtIndex(source, CGImageSourceGetPrimaryImageIndex(source), options);
        CFRelease(options);
    }
    CFRelease(max);
    if (!image || CGImageSourceGetStatus(source) != kCGImageStatusComplete) goto done;
    size_t w = CGImageGetWidth(image), h = CGImageGetHeight(image);
    if (!w || !h || w + 1 < width || w > width + 1 || h + 1 < height || h > height + 1) goto done;

    CGColorSpaceRef srgb = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    if (!srgb) goto done;
    CGContextRef canvas = CGBitmapContextCreate(rgba, width, height, 8, width * 4, srgb,
                                                kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    CGColorSpaceRelease(srgb);
    if (!canvas) goto done;
    CGContextSetBlendMode(canvas, kCGBlendModeCopy);
    CGContextDrawImage(canvas, CGRectMake(0, 0, width, height), image);
    CGContextRelease(canvas);
    ok = true;
done:
    if (image) CGImageRelease(image);
    CFRelease(source);
    return ok;
}
