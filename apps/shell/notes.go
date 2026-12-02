package main

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// What the car's screen is told of the phone's notifications.
//
// D4RKSHELL is the phone's notification service and decides what a driver
// may be shown (D4RKSIDE-Linux's shell/crates/comp/src/car.rs): the phone ringing, a text, a
// calendar reminder, a chat app the owner named. It writes one line of JSON
// per notification, and one per withdrawal, to a socket in its runtime
// directory. This reads them and puts up the banner.
//
// Nothing read here is logged: a line is a message's text or a caller's name.

const (
	// ringHold is how long a ringing banner stays with no word that the
	// ringing stopped; the phone gives up on a call well before this.
	ringHold = 90 * time.Second
	// maxNoteLine bounds a line: a 96 px picture in hex is 74 KB.
	maxNoteLine = 256 << 10
)

type carNote struct {
	ID     uint32  `json:"id"`
	Close  *uint32 `json:"close"`
	Kind   string  `json:"kind"`
	Title  string  `json:"title"`
	Body   string  `json:"body"`
	Sticky bool    `json:"sticky"`
	Icon   *struct {
		W    int    `json:"w"`
		H    int    `json:"h"`
		RGBA string `json:"rgba"`
	} `json:"icon"`
}

// notesSocket is where D4RKSHELL listens.
func notesSocket() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return filepath.Join(dir, "d4rkside", "car-notes")
}

// watchNotes reads the shell's lines for as long as the plugin lives,
// connecting again whenever the shell restarts.
func (s *Shell) watchNotes(path string) {
	for {
		if c, err := net.Dial("unix", path); err == nil {
			r := bufio.NewReaderSize(c, maxNoteLine)
			for {
				line, err := r.ReadSlice('\n')
				if err != nil {
					break
				}
				s.feed(line, time.Now())
			}
			c.Close()
			// The word that a call stopped ringing can no longer arrive.
			s.dropFed()
		}
		time.Sleep(3 * time.Second)
	}
}

// feed takes one line from the shell.
func (s *Shell) feed(line []byte, now time.Time) {
	var n carNote
	if json.Unmarshal(line, &n) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if n.Close != nil {
		if s.note != nil && s.note.fed && s.note.id == *n.Close {
			s.note = nil
		}
		return
	}
	if n.Kind == "" || (n.Title == "" && n.Body == "") {
		return
	}
	// The phone ringing is not covered by a text that arrives meanwhile.
	if cur := s.note; cur != nil && cur.sticky && now.Before(cur.until) && !n.Sticky && cur.id != n.ID {
		return
	}
	hold := noteHold
	if n.Sticky {
		hold = ringHold
	}
	b := &banner{id: n.ID, kind: n.Kind, fed: true, sticky: n.Sticky, title: n.Title, body: n.Body, until: now.Add(hold)}
	if n.Icon != nil {
		b.icon = notePicture(n.Icon.W, n.Icon.H, n.Icon.RGBA)
	}
	s.note = b
}

func (s *Shell) dropFed() {
	s.mu.Lock()
	if s.note != nil && s.note.fed && s.note.sticky {
		s.note = nil
	}
	s.mu.Unlock()
}

// notePicture is a sender's picture: premultiplied RGBA, as hex.
func notePicture(w, h int, hexed string) *image.RGBA {
	if w < 1 || h < 1 || w > 512 || h > 512 || len(hexed) != w*h*8 {
		return nil
	}
	pix, err := hex.DecodeString(hexed)
	if err != nil {
		return nil
	}
	return &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
}

// bannerRect is where a banner sits: across the top of the app area, taller
// and wider for the phone ringing.
func bannerRect(w, h int, ringing bool) image.Rectangle {
	rw := railWidth(w, h)
	bw, bh := 840.0, 116.0
	if ringing {
		bw, bh = 920.0, 156.0
	}
	width := min(px(h, bw), w-rw-px(h, 48))
	x0 := rw + (w-rw-width)/2
	return image.Rect(x0, px(h, 18), x0+width, px(h, 18)+px(h, bh))
}

func (s *Shell) drawBanner(dst *image.RGBA, look *Look, now time.Time) {
	s.mu.Lock()
	n := s.note
	s.mu.Unlock()
	if n == nil || now.After(n.until) {
		return
	}
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	ringing := n.kind == "call"
	r := bannerRect(w, h, ringing)
	bh := r.Dy()
	rad := s.radius(look, bh)
	fillRound(dst, r.Add(image.Pt(0, px(h, 3))), rad, withAlpha(color.NRGBA{A: 255}, 35))
	fillRound(dst, r, rad, look.SurfaceHigh)
	fill(dst, image.Rect(r.Min.X+px(h, 14), r.Min.Y+px(h, 20), r.Min.X+px(h, 19), r.Max.Y-px(h, 20)), look.Accent)

	// The sender's picture, or what kind of thing this is.
	is := bh - px(h, 36)
	ir := image.Rect(r.Min.X+px(h, 34), r.Min.Y+(bh-is)/2, r.Min.X+px(h, 34)+is, r.Min.Y+(bh-is)/2+is)
	switch {
	case n.icon != nil:
		draw.Draw(dst, ir, scaled(n.icon, is), image.Point{}, draw.Over)
	case n.kind != "":
		drawKind(dst, ir, n.kind, look)
	default:
		ir.Max.X = ir.Min.X - px(h, 16)
	}
	x := ir.Max.X + px(h, 18)
	room := r.Max.X - px(h, 22) - x

	if ringing {
		// "Incoming call" small, who it is as the line to read, and under
		// it what the phone knows of them (where from, what kind of number,
		// a warning). The phone writes those as "who · this · that".
		kicker := textFace(s.kit, px(h, 23))
		who := textFace(s.kit, px(h, 38))
		about := textFace(s.kit, px(h, 24))
		name, rest := n.body, ""
		if name == "" {
			name = n.title
		}
		if parts := strings.Split(name, " · "); len(parts) > 1 {
			name, rest = parts[0], strings.Join(parts[1:], ", ")
		}
		if rest == "" {
			kicker.draw(dst, kicker.fit(n.title, room), x, r.Min.Y+bh*30/100, look.Accent, false)
			who.draw(dst, who.fit(name, room), x, r.Min.Y+bh*63/100, look.Ink, false)
			return
		}
		kicker.draw(dst, kicker.fit(n.title, room), x, r.Min.Y+bh*22/100, look.Accent, false)
		who.draw(dst, who.fit(name, room), x, r.Min.Y+bh*51/100, look.Ink, false)
		about.draw(dst, about.fit(rest, room), x, r.Min.Y+bh*80/100, look.DimInk, false)
		return
	}
	title := textFace(s.kit, px(h, 30))
	body := textFace(s.kit, px(h, 25))
	if n.body == "" {
		title.draw(dst, title.fit(n.title, room), x, r.Min.Y+bh/2, look.Ink, false)
		return
	}
	title.draw(dst, title.fit(n.title, room), x, r.Min.Y+bh*33/100, look.Ink, false)
	body.draw(dst, body.fit(n.body, room), x, r.Min.Y+bh*68/100, look.DimInk, false)
}

// drawKind is a badge in the accent saying what a banner is, for a sender
// with no picture: a phone, a speech bubble, a calendar page.
func drawKind(dst *image.RGBA, r image.Rectangle, kind string, look *Look) {
	u := float64(r.Dx())
	cx, cy := float64(r.Min.X)+u/2, float64(r.Min.Y)+u/2
	fillCircle(dst, cx, cy, u/2, look.Accent)
	ink := look.OnAccent
	at := func(x0, y0, x1, y1 float64) image.Rectangle {
		return image.Rect(int(cx+x0*u), int(cy+y0*u), int(cx+x1*u), int(cy+y1*u))
	}
	switch kind {
	case "call":
		// A phone: its body, its screen, its button.
		fillRound(dst, at(-0.17, -0.29, 0.17, 0.29), int(u*0.06), ink)
		fill(dst, at(-0.12, -0.21, 0.12, 0.15), look.Accent)
		fillCircle(dst, cx, cy+0.22*u, u*0.035, look.Accent)
	case "calendar":
		// A page with its binding and two rows of days.
		fillRound(dst, at(-0.26, -0.22, 0.26, 0.26), int(u*0.06), ink)
		fill(dst, at(-0.20, -0.06, 0.20, 0.20), look.Accent)
		for row := 0; row < 2; row++ {
			for col := 0; col < 3; col++ {
				x0 := -0.15 + float64(col)*0.115
				y0 := -0.01 + float64(row)*0.105
				fill(dst, at(x0, y0, x0+0.07, y0+0.06), ink)
			}
		}
		fillRound(dst, at(-0.15, -0.30, -0.09, -0.16), int(u*0.03), ink)
		fillRound(dst, at(0.09, -0.30, 0.15, -0.16), int(u*0.03), ink)
	default:
		// A speech bubble with its tail; three dots in it for a chat app.
		fillRound(dst, at(-0.28, -0.22, 0.28, 0.14), int(u*0.10), ink)
		for i := 0; i < int(u*0.14); i++ {
			y := int(cy+0.14*u) + i
			fill(dst, image.Rect(int(cx-0.16*u), y, int(cx-0.16*u)+int(u*0.14)-i, y+1), ink)
		}
		if kind == "chat" {
			for i := -1; i <= 1; i++ {
				fillCircle(dst, cx+float64(i)*0.14*u, cy-0.04*u, u*0.04, look.Accent)
			}
		}
	}
}

// tapBanner hides a banner that is touched, and says whether the touch was
// its own. A ringing one too: the call itself is untouched by that.
func (s *Shell) tapBanner(x, y, action int, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if action != 1 {
		mine := s.noteTouch
		if action == 0 {
			s.noteTouch = false
		}
		return mine
	}
	s.noteTouch = false
	n := s.note
	if n == nil || now.After(n.until) || !image.Pt(x, y).In(bannerRect(s.w, s.h, n.kind == "call")) {
		return false
	}
	s.note, s.noteTouch = nil, true
	return true
}
