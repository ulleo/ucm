//go:build nativewebp && cgo

package pagecodec

/*
#cgo CFLAGS: -O3 -DNDEBUG -DWEBP_USE_THREAD
#include "src/webp/encode.h"

static size_t encodePage(const uint8_t* pixels, int width, int height, int stride,
                         int lossless, int quality, int method, uint8_t** data) {
	WebPConfig config;
	WebPPicture picture;
	WebPMemoryWriter writer;
	if (!WebPConfigInit(&config) || !WebPPictureInit(&picture)) return 0;
	config.quality = quality;
	config.method = method;
	config.lossless = lossless;
	config.exact = 1;
	picture.width = width;
	picture.height = height;
	picture.use_argb = 1;
	WebPMemoryWriterInit(&writer);
	picture.writer = WebPMemoryWrite;
	picture.custom_ptr = &writer;

	int ok = WebPPictureImportRGBA(&picture, pixels, stride) && WebPEncode(&config, &picture);
	WebPPictureFree(&picture);
	if (!ok) {
		WebPMemoryWriterClear(&writer);
		return 0;
	}
	*data = writer.mem;
	return writer.size;
}
*/
import "C"

import (
	"image"
	"math"
	"runtime"
	"sync"
	"unsafe"
)

// The native lossy path uses much less scratch space than lossless WebP.
// Reserve one third of the lossless budget per JPEG pixel, rounding up.
const jpegPixelsPerUnit = 3

// libwebp 1.6.0 uses pthread mutexes for DSP initialization only outside
// Windows. Initialize both paths and alpha handling before sharing them.
var prepareWebP = sync.OnceValue(func() error {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Pix[3], img.Pix[7] = 128, 255
	for _, lossless := range []bool{false, true} {
		if _, err := encodeNative(img, lossless); err != nil {
			return err
		}
	}
	return nil
})

func encodeWebP(img *image.NRGBA, lossless bool) ([]byte, error) {
	if runtime.GOOS == "windows" {
		if err := prepareWebP(); err != nil {
			return nil, err
		}
	}
	return encodeNative(img, lossless)
}

func encodeNative(img *image.NRGBA, lossless bool) ([]byte, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if err := checkSize(w, h); err != nil {
		return nil, err
	}
	if img.Stride < 4*w || img.Stride > math.MaxInt32 || len(img.Pix) < (h-1)*img.Stride+4*w {
		return nil, errEncode
	}
	var mode C.int
	if lossless {
		mode = 1
	}
	var data *C.uint8_t
	n := C.encodePage((*C.uint8_t)(&img.Pix[0]), C.int(w), C.int(h),
		C.int(img.Stride), mode, webPQuality, webPMethod, &data)
	defer C.WebPFree(unsafe.Pointer(data))
	if n == 0 || n > math.MaxInt32 {
		return nil, errEncode
	}
	return C.GoBytes(unsafe.Pointer(data), C.int(n)), nil
}
