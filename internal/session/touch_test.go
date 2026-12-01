package session_test

import (
	"testing"

	"github.com/cargadgetd/cargadgetd/internal/session"
)

func TestParseTouch(t *testing.T) {
	// InputEvent: field3 TouchEvent { field1 TouchLocation {x=640,y=400,pid=0}, field3 action=Press }
	// Hand-built protobuf
	loc := []byte{0x08, 0x80, 0x05, 0x10, 0x90, 0x03, 0x18, 0x00} // x=640 y=400 pid=0
	te := []byte{0x0a, byte(len(loc))}
	te = append(te, loc...)
	te = append(te, 0x18, 0x00) // action Press
	body := []byte{0x1a, byte(len(te))}
	body = append(body, te...)
	msg := append([]byte{0x80, 0x01}, body...)

	touch, ok := session.ParseTouch(msg)
	if !ok {
		t.Fatal("parse failed")
	}
	if touch.X != 640 || touch.Y != 400 {
		t.Fatalf("got %+v", touch)
	}
	if touch.Action != 0 && touch.Action != 5 {
		t.Fatal("expected press")
	}
}

func TestParseLiviTouch(t *testing.T) {
	// LIVI touch(1000, Down, x=10 y=20 id=0).
	msg := []byte{
		0x08, 0xe8, 0x07, 0x1a, 0x0c, 0x0a, 0x06, 0x08, 0x0a, 0x10, 0x14, 0x18, 0x00, 0x10, 0x00, 0x18, 0x00,
	}
	touch, ok := session.ParseTouch(msg)
	if !ok || touch.X != 10 || touch.Y != 20 || touch.Action != 0 {
		t.Fatalf("%+v %v", touch, ok)
	}
}

// A pinch: two fingers down, the second one just landed.
func TestParseTouchesKeepsEveryFinger(t *testing.T) {
	finger := func(x, y, id byte) []byte {
		loc := []byte{0x08, x, 0x10, y, 0x18, id}
		return append([]byte{0x0a, byte(len(loc))}, loc...)
	}
	te := append(finger(10, 20, 0), finger(60, 70, 1)...)
	te = append(te, 0x10, 0x01) // the one that changed
	te = append(te, 0x18, 0x05) // PointerDown
	msg := append([]byte{0x80, 0x01, 0x1a, byte(len(te))}, te...)

	got, ok := session.ParseTouches(msg)
	if !ok || len(got.Fingers) != 2 {
		t.Fatalf("%+v %v", got, ok)
	}
	if got.Fingers[0] != (session.Finger{ID: 0, X: 10, Y: 20}) || got.Fingers[1] != (session.Finger{ID: 1, X: 60, Y: 70}) {
		t.Fatalf("fingers %+v", got.Fingers)
	}
	if got.Action != 5 || got.Index != 1 {
		t.Fatalf("action %d index %d", got.Action, got.Index)
	}
	// What a single-finger shell is given has not changed.
	one, ok := session.ParseTouch(msg)
	if !ok || one.X != 10 || one.Y != 20 || one.Action != 5 {
		t.Fatalf("first finger %+v %v", one, ok)
	}
	// An index past the fingers is not trusted.
	te[len(te)-3] = 9
	msg = append([]byte{0x80, 0x01, 0x1a, byte(len(te))}, te...)
	if got, _ := session.ParseTouches(msg); got.Index != 0 {
		t.Fatalf("index %d", got.Index)
	}
}

func TestParseTouchesNeedsAFinger(t *testing.T) {
	if _, ok := session.ParseTouches([]byte{0x80, 0x01, 0x1a, 0x02, 0x18, 0x00}); ok {
		t.Fatal("a touch with no finger parsed")
	}
}
