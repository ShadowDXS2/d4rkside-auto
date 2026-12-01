// D4RKSIDE's map for the car screen, drawn by the CoMaps engine: a cargadgetd
// app plugin (libcargadgetd_app_comaps.so) beside the map there already is.
// The engine itself is another program (apps/auto/mapcore); this is the glass
// over it. It wears the phone's theme the way the car shell does (kit.go and
// paint.go are the shell's own files, draw.go is Satellites').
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
	viewName = C.CString("CoMaps")
	iconC    *C.uint8_t
	app      = newView(NewKit(DefaultKitDir()), newLink(runtimeDir()))
)

//export cargadgetd_app_comaps_icon
func cargadgetd_app_comaps_icon(w, h *C.int) *C.uint8_t {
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

//export cargadgetd_app_comaps_init
func cargadgetd_app_comaps_init(*C.struct_cargadgetd_host) {}

//export cargadgetd_app_comaps_draw
func cargadgetd_app_comaps_draw(rgba *C.uint32_t, w, h, stride C.int) {
	if rgba == nil || w < 1 || h < 1 || stride < w*4 {
		return
	}
	pix := unsafe.Slice((*uint8)(unsafe.Pointer(rgba)), int(h)*int(stride))
	dst := &image.RGBA{Pix: pix, Stride: int(stride), Rect: image.Rect(0, 0, int(w), int(h))}
	app.Draw(dst, time.Now())
}

//export cargadgetd_app_comaps_touch
func cargadgetd_app_comaps_touch(x, y, action C.int) {
	app.Touch(int(x), int(y), int(action))
}

// Every finger, from a shell that passes them on (cg_shell.h): pts is n
// triplets of id, x, y.
//
//export cargadgetd_app_comaps_touches
func cargadgetd_app_comaps_touches(pts *C.int32_t, n, action, index C.int) {
	if pts == nil || n < 1 || n > 16 {
		return
	}
	raw := unsafe.Slice((*int32)(unsafe.Pointer(pts)), int(n)*3)
	all := make([]finger, int(n))
	for i := range all {
		all[i] = finger{raw[i*3], raw[i*3+1], raw[i*3+2]}
	}
	app.Touches(all, int(action), int(index))
}

//export cargadgetd_app_comaps_pause
func cargadgetd_app_comaps_pause() { app.Rest() }

//export cargadgetd_app_comaps_resume
func cargadgetd_app_comaps_resume() {}

//export cargadgetd_app_comaps_stop
func cargadgetd_app_comaps_stop() { app.Stop() }

//export cargadgetd_app_comaps_name
func cargadgetd_app_comaps_name() *C.char { return viewName }

// The fix goes to the engine, which draws the car there. It is held in
// memory, here and in the engine, and written nowhere.
//
//export cargadgetd_app_comaps_gps_fix
func cargadgetd_app_comaps_gps_fix(hasPos C.int, lat, lon, acc C.double, hasSpeed, kmh, hasCourse C.int, course C.double, err *C.char) {
	app.Fix(hasPos != 0, float64(lat), float64(lon), float64(acc), hasSpeed != 0, int(kmh), hasCourse != 0, float64(course), time.Now())
}

func main() {}
