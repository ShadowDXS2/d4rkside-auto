// d4rkside-auto's head-unit shell: a cargadgetd shell plugin
// (libcargadgetd_shell_d4rkside.so) that wears the phone's theme.
package main

/*
#include <stdint.h>

typedef void (*cg_draw_fn)(uint32_t *rgba, int w, int h, int stride);
typedef void (*cg_touch_fn)(int x, int y, int action);
typedef void (*cg_ctrl_fn)(void);

static void cg_call_draw(void *fn, uint32_t *rgba, int w, int h, int stride) {
	if (fn && rgba)
		((cg_draw_fn)fn)(rgba, w, h, stride);
}
static void cg_call_touch(void *fn, int x, int y, int action) {
	if (fn)
		((cg_touch_fn)fn)(x, y, action);
}
static void cg_call_ctrl(void *fn) {
	if (fn)
		((cg_ctrl_fn)fn)();
}
*/
import "C"

import (
	"image"
	"sync"
	"time"
	"unsafe"
)

// The plugin ABI is cargadgetd's shell ABI (cg_shell.h), id "d4rkside".

var shell = New(1280, 720, DefaultKitDir())

func wrapDraw(fn unsafe.Pointer) func(*image.RGBA) {
	if fn == nil {
		return nil
	}
	return func(dst *image.RGBA) {
		if dst == nil || len(dst.Pix) == 0 {
			return
		}
		b := dst.Bounds()
		C.cg_call_draw(fn, (*C.uint32_t)(unsafe.Pointer(&dst.Pix[0])), C.int(b.Dx()), C.int(b.Dy()), C.int(dst.Stride))
	}
}

func wrapTouch(fn unsafe.Pointer) func(int, int, int) {
	if fn == nil {
		return nil
	}
	return func(x, y, action int) { C.cg_call_touch(fn, C.int(x), C.int(y), C.int(action)) }
}

func wrapCtrl(fn unsafe.Pointer) func() {
	if fn == nil {
		return nil
	}
	return func() { C.cg_call_ctrl(fn) }
}

// copyIcon takes the daemon's bytes, which live only for the call.
func copyIcon(p *C.uint8_t, w, h, stride int) *image.RGBA {
	if p == nil || w < 1 || h < 1 {
		return nil
	}
	if stride < w*4 {
		stride = w * 4
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(p)), h*stride)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+w*4], src[y*stride:y*stride+w*4])
	}
	return dst
}

//export cargadgetd_shell_d4rkside_init
func cargadgetd_shell_d4rkside_init(frameMS, w, h C.int) {
	shell.Init(int(frameMS), int(w), int(h))
	// The phone's notifications, from its shell (notes.go).
	notesOnce.Do(func() { go shell.watchNotes(notesSocket()) })
}

var notesOnce sync.Once

//export cargadgetd_shell_d4rkside_app
func cargadgetd_shell_d4rkside_app(id, name *C.char, icon *C.uint8_t, iconW, iconH, iconStride C.int, draw, touch, pause, resume unsafe.Pointer) {
	shell.Add(&App{
		ID:     C.GoString(id),
		Name:   C.GoString(name),
		Icon:   copyIcon(icon, int(iconW), int(iconH), int(iconStride)),
		draw:   wrapDraw(draw),
		touch:  wrapTouch(touch),
		pause:  wrapCtrl(pause),
		resume: wrapCtrl(resume),
	})
}

//export cargadgetd_shell_d4rkside_notif
func cargadgetd_shell_d4rkside_notif(title, body *C.char, icon *C.uint8_t, iconW, iconH, iconStride C.int) {
	shell.Notify(C.GoString(title), C.GoString(body), copyIcon(icon, int(iconW), int(iconH), int(iconStride)), time.Now())
}

//export cargadgetd_shell_d4rkside_draw
func cargadgetd_shell_d4rkside_draw(rgba *C.uint32_t, w, h, stride C.int, nowMS C.int64_t) {
	if rgba == nil || w < 1 || h < 1 || stride < w*4 {
		return
	}
	pix := unsafe.Slice((*byte)(unsafe.Pointer(rgba)), int(h)*int(stride))
	dst := &image.RGBA{Pix: pix, Stride: int(stride), Rect: image.Rect(0, 0, int(w), int(h))}
	shell.Draw(dst, time.UnixMilli(int64(nowMS)))
}

//export cargadgetd_shell_d4rkside_touch
func cargadgetd_shell_d4rkside_touch(x, y, action C.int) {
	shell.Touch(int(x), int(y), int(action))
}

//export cargadgetd_shell_d4rkside_huinput
func cargadgetd_shell_d4rkside_huinput(event *C.char, pressed C.int) {
	shell.HuInput(C.GoString(event), int(pressed))
}

//export cargadgetd_shell_d4rkside_stop
func cargadgetd_shell_d4rkside_stop() {}

func main() {}
