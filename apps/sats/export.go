// D4RKSIDE's Satellites for the car screen: a cargadgetd app plugin
// (libcargadgetd_app_sats.so) in place of upstream's, which only flashed a
// line when a satellite came or went. It wears the phone's theme the way the
// car shell does (kit.go and paint.go are the shell's own files).
package main

/*
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

struct cargadgetd_host;
*/
import "C"

import (
	"image"
	"time"
	"unsafe"
)

var (
	satsName = C.CString("Satellites")
	iconC    *C.uint8_t
	app      = newSats(NewKit(DefaultKitDir()))
)

//export cargadgetd_app_sats_icon
func cargadgetd_app_sats_icon(w, h *C.int) *C.uint8_t {
	img := appIcon(96)
	if iconC == nil {
		n := C.size_t(len(img.Pix))
		iconC = (*C.uint8_t)(C.malloc(n))
		if iconC != nil {
			C.memcpy(unsafe.Pointer(iconC), unsafe.Pointer(&img.Pix[0]), n)
		}
	}
	if w != nil {
		*w = 96
	}
	if h != nil {
		*h = 96
	}
	return iconC
}

//export cargadgetd_app_sats_init
func cargadgetd_app_sats_init(*C.struct_cargadgetd_host) {}

//export cargadgetd_app_sats_draw
func cargadgetd_app_sats_draw(rgba *C.uint32_t, w, h, stride C.int) {
	if rgba == nil || w < 1 || h < 1 || stride < w*4 {
		return
	}
	pix := unsafe.Slice((*uint8)(unsafe.Pointer(rgba)), int(h)*int(stride))
	dst := &image.RGBA{Pix: pix, Stride: int(stride), Rect: image.Rect(0, 0, int(w), int(h))}
	app.Draw(dst, time.Now())
}

//export cargadgetd_app_sats_touch
func cargadgetd_app_sats_touch(x, y, action C.int) {
	app.Touch(int(x), int(y), int(action))
}

//export cargadgetd_app_sats_pause
func cargadgetd_app_sats_pause() {}

//export cargadgetd_app_sats_resume
func cargadgetd_app_sats_resume() {}

//export cargadgetd_app_sats_stop
func cargadgetd_app_sats_stop() {}

//export cargadgetd_app_sats_name
func cargadgetd_app_sats_name() *C.char { return satsName }

// The fix: only how good it is and how the car is moving are kept. Where it
// is goes no further than this call.
//
//export cargadgetd_app_sats_gps_fix
func cargadgetd_app_sats_gps_fix(hasPos C.int, lat, lon, acc C.double, hasSpeed, kmh, hasCourse C.int, course C.double, err *C.char) {
	_, _ = lat, lon
	app.Fix(hasPos != 0, float64(acc), hasSpeed != 0, int(kmh), hasCourse != 0, float64(course), time.Now())
}

//export cargadgetd_app_sats_gps_sat
func cargadgetd_app_sats_gps_sat(gain C.int, kicker, title, sub, detail, flag *C.char) {
	app.Event(gain != 0, C.GoString(title), C.GoString(sub), time.Now())
}

// The satellites in view and the state of the fix, as JSON, about once a
// second (d4rkside-cargadgetd, cg_app.h).
//
//export cargadgetd_app_sats_gps_sky
func cargadgetd_app_sats_gps_sky(doc *C.char) {
	if doc == nil {
		return
	}
	app.Sky(C.GoString(doc), time.Now())
}

func main() {}
