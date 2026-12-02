package main

import (
	"image"
	"image/color"
	"image/draw"
	"sync"
	"time"
	"unicode/utf8"
)

// Shell is the head-unit screen: a rail on the left (clock, home, recent
// apps) and the home grid or the open app beside it. cargadgetd owns the
// plugins, audio, touch mapping and encoding; this only draws and routes.
type Shell struct {
	mu      sync.Mutex
	w, h    int
	frameMS int
	apps    []*App
	byID    map[string]*App
	recent  []string
	fg      string
	page    int
	note    *banner
	// a touch that began on a banner and dismissed it
	noteTouch bool

	kit *Kit

	// touch
	downX, downY int
	down         bool
	swiping      bool
	pressed      string
	// A gesture, when the head unit reports every finger: the first finger
	// down leads it, and grab is the app that was handed all of them.
	fingers bool
	lead    int32
	grab    *App

	// caches, thrown away when the kit's generation moves
	gen   int
	wall  *image.RGBA
	icons map[iconKey]*image.RGBA
}

type iconKey struct {
	id string
	n  int
}

// App is one loaded plugin. draw/touch/pause/resume run on the video tick.
type App struct {
	ID, Name string
	Icon     *image.RGBA
	draw     func(dst *image.RGBA)
	touch    func(x, y, action int)
	// touches is every finger, for an app that exports _touches: id, x, y
	// for each one on the glass, and which of them came down or lifted.
	touches func(pts []int32, action, index int)
	pause   func()
	resume  func()
	resumed bool
	buf     *image.RGBA
}

type banner struct {
	title, body string
	icon        *image.RGBA
	until       time.Time
	// From the phone's shell (notes.go): its id there, what kind of thing
	// it is, and whether it stays until it is withdrawn (the phone ringing).
	id     uint32
	kind   string
	fed    bool
	sticky bool
}

const noteHold = 8 * time.Second

func New(w, h int, kitDir string) *Shell {
	if w < 1 {
		w = 1280
	}
	if h < 1 {
		h = 720
	}
	return &Shell{w: w, h: h, byID: map[string]*App{}, kit: NewKit(kitDir), icons: map[iconKey]*image.RGBA{}}
}

func (s *Shell) Init(frameMS, w, h int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if frameMS > 0 {
		s.frameMS = frameMS
	}
	if w > 0 {
		s.w = w
	}
	if h > 0 {
		s.h = h
	}
}

func (s *Shell) Add(a *App) {
	if a == nil || a.ID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[a.ID]; ok {
		return
	}
	cp := *a
	cp.buf, cp.resumed = nil, false
	s.apps = append(s.apps, &cp)
	s.byID[cp.ID] = &cp
}

func (s *Shell) Notify(title, body string, icon *image.RGBA, now time.Time) {
	s.mu.Lock()
	s.note = &banner{title: title, body: body, icon: icon, until: now.Add(noteHold)}
	s.mu.Unlock()
}

// HuInput is a head-unit key.
func (s *Shell) HuInput(event string, pressed int) {
	if pressed == 0 {
		return
	}
	switch event {
	case "home", "back":
		s.goHome()
	case "media":
		s.open("music")
	case "navigation":
		s.open("maps")
	}
}

// ---- layout

// unit is one design pixel at the 720-line canvas.
func unit(h int) float64 { return float64(h) / 720 }

func px(h int, v float64) int { return int(v*unit(h) + 0.5) }

func railWidth(w, h int) int {
	rw := px(h, 132)
	if rw > w/4 {
		rw = w / 4
	}
	return rw
}

// The rail from the top: status (two rows), the clock, the date, then the
// home button at railTop and the recents below it.
const (
	railStatus1 = 30
	railStatus2 = 66
	railClock   = 106
	railDate    = 140
	railTop     = 168
)

// railSlots: the home button, then recents, each a square tile.
func railSlots(w, h, n int) (home image.Rectangle, rec []image.Rectangle) {
	rw := railWidth(w, h)
	tile := rw * 62 / 100
	x0 := (rw - tile) / 2
	y := px(h, railTop)
	home = image.Rect(x0, y, x0+tile, y+tile)
	y += tile + px(h, 18)
	for i := 0; i < n; i++ {
		if y+tile > h-px(h, 12) {
			break
		}
		rec = append(rec, image.Rect(x0, y, x0+tile, y+tile))
		y += tile + px(h, 14)
	}
	return home, rec
}

type cell struct{ tile, hit image.Rectangle }

// grid lays out area as pages of cells. perPage is cols*rows.
func grid(area image.Rectangle, h int) (tile, cols, rows int) {
	tile = px(h, 132)
	label := px(h, 40)
	gap := px(h, 36)
	cols = (area.Dx() - 2*px(h, 40) + gap) / (tile + gap)
	rows = (area.Dy() - px(h, 70) - px(h, 40) + gap) / (tile + label + gap)
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	return
}

func cells(area image.Rectangle, h, n int) []cell {
	tile, cols, rows := grid(area, h)
	label := px(h, 40)
	gap := px(h, 36)
	per := cols * rows
	if n > per {
		n = per
	}
	used := cols
	if n < cols {
		used = n
	}
	usedRows := (n + cols - 1) / cols
	if usedRows < 1 {
		usedRows = 1
	}
	gw := used*tile + (used-1)*gap
	gh := usedRows*(tile+label) + (usedRows-1)*gap
	x0 := area.Min.X + (area.Dx()-gw)/2
	y0 := area.Min.Y + (area.Dy()-px(h, 50)-gh)/2
	if y0 < area.Min.Y+px(h, 30) {
		y0 = area.Min.Y + px(h, 30)
	}
	out := make([]cell, n)
	for i := range out {
		c, r := i%cols, i/cols
		x := x0 + c*(tile+gap)
		y := y0 + r*(tile+label+gap)
		t := image.Rect(x, y, x+tile, y+tile)
		out[i] = cell{tile: t, hit: image.Rect(x-gap/2, y-gap/2, x+tile+gap/2, y+tile+label+gap/2)}
	}
	return out
}

func pages(n, per int) int {
	if per < 1 {
		per = 1
	}
	p := (n + per - 1) / per
	if p < 1 {
		p = 1
	}
	return p
}

// ---- drawing

func (s *Shell) Draw(dst *image.RGBA, now time.Time) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 1 || h < 1 {
		return
	}
	look, gen := s.kit.Look(now)

	s.mu.Lock()
	s.w, s.h = w, h
	if gen != s.gen {
		s.gen = gen
		s.wall = nil
		s.icons = map[iconKey]*image.RGBA{}
	}
	if look.Wallpaper != nil && (s.wall == nil || s.wall.Rect.Dx() != w || s.wall.Rect.Dy() != h) {
		s.wall = cover(look.Wallpaper, w, h)
	}
	wall := s.wall
	fg := s.fg
	apps := append([]*App(nil), s.apps...)
	recent := append([]string(nil), s.recent...)
	page := s.page
	pressed := s.pressed
	s.mu.Unlock()

	if wall != nil {
		draw.Draw(dst, b, wall, image.Point{}, draw.Src)
	} else {
		fill(dst, b, look.Background)
	}

	rw := railWidth(w, h)
	content := image.Rect(rw, 0, w, h)
	if fg == "" {
		s.drawHome(dst, content, look, apps, page, pressed)
	} else if a := s.app(fg); a != nil {
		s.resumeApp(a)
		if fr := a.paint(content.Dx(), content.Dy()); fr != nil {
			draw.Draw(dst, content, fr, fr.Bounds().Min, draw.Src)
		}
	}
	// The rail is glass over the wallpaper on the home screen only. Beside
	// an app it is the edge of that app, and wallpaper showing through a
	// strip down the side of a map reads as something left behind.
	s.drawRail(dst, look, fg, recent, pressed, now, wall != nil && fg == "")
	s.drawBanner(dst, look, now)
}

func (s *Shell) drawRail(dst *image.RGBA, look *Look, fg string, recent []string, pressed string, now time.Time, wall bool) {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	rw := railWidth(w, h)
	panel := look.Surface
	if wall {
		panel = withAlpha(panel, look.PanelOpacity)
	}
	fill(dst, image.Rect(0, 0, rw, h), panel)
	fill(dst, image.Rect(rw-1, 0, rw, h), withAlpha(look.Outline, 40))

	s.drawStatus(dst, look, s.kit.Status(), rw/2, px(h, railStatus1), px(h, railStatus2))
	clock := textFace(s.kit, px(h, 38))
	clock.draw(dst, now.Format("15:04"), rw/2, px(h, railClock), look.Ink, true)
	date := textFace(s.kit, px(h, 17))
	date.draw(dst, now.Format("Mon 2"), rw/2, px(h, railDate), look.DimInk, true)

	home, slots := railSlots(w, h, len(recent))
	s.railTile(dst, look, home, "home", fg == "" || pressed == "rail:home", true)
	for i, r := range slots {
		id := recent[i]
		s.railTile(dst, look, r, id, fg == id || pressed == "rail:"+id, false)
		if fg == id {
			bar := px(h, 5)
			fillRound(dst, image.Rect(0, r.Min.Y+r.Dy()/4, bar, r.Max.Y-r.Dy()/4), bar/2, look.Accent)
		}
	}
}

func (s *Shell) railTile(dst *image.RGBA, look *Look, r image.Rectangle, id string, lit, isHome bool) {
	h := dst.Rect.Dy()
	pad := r.Inset(-px(h, 8))
	if lit {
		fillRound(dst, pad, s.radius(look, pad.Dx()), look.AccentSoft)
	}
	if isHome {
		if ic := s.icon(look, nil, "home", r.Dx()); ic != nil {
			draw.Draw(dst, r, ic, image.Point{}, draw.Over)
		} else {
			drawHouse(dst, r, look.Ink)
		}
		return
	}
	s.drawIcon(dst, look, s.app(id), r)
}

func (s *Shell) radius(look *Look, size int) int {
	// theme.radius is for the phone's 64-ish px tiles; keep the same
	// proportion on a car-sized one.
	return look.Radius * size / 64
}

// plateOpacity is how much of the background shows through the plate behind
// each home icon, in percent of the plate's own colour.
const plateOpacity = 62

func (s *Shell) drawHome(dst *image.RGBA, area image.Rectangle, look *Look, apps []*App, page int, pressed string) {
	h := dst.Rect.Dy()
	if len(apps) == 0 {
		t := textFace(s.kit, px(h, 30))
		cx := (area.Min.X + area.Max.X) / 2
		t.draw(dst, "No car apps", cx, area.Min.Y+area.Dy()/2-px(h, 20), look.Ink, true)
		d := textFace(s.kit, px(h, 19))
		d.draw(dst, "./58-auto.sh apps installs them", cx, area.Min.Y+area.Dy()/2+px(h, 20), look.DimInk, true)
		return
	}
	_, cols, rows := grid(area, h)
	per := cols * rows
	np := pages(len(apps), per)
	if page >= np {
		page = np - 1
	}
	start := page * per
	end := min(start+per, len(apps))
	slice := apps[start:end]
	label := textFace(s.kit, px(h, 21))
	for i, c := range cells(area, h, len(slice)) {
		a := slice[i]
		rad := s.radius(look, c.tile.Dx())
		// A plate in the theme's background behind the icon and its name,
		// so neither is lost on a busy wallpaper.
		plate := image.Rect(c.tile.Min.X-px(h, 9), c.tile.Min.Y-px(h, 9), c.tile.Max.X+px(h, 9), c.tile.Max.Y+px(h, 42))
		fillRound(dst, plate, s.radius(look, plate.Dx())+px(h, 4), withAlpha(look.Background, plateOpacity))
		if look.TileOpacity > 0 {
			fillRound(dst, c.tile, rad, withAlpha(look.Surface, look.TileOpacity))
		}
		if pressed == "app:"+a.ID {
			fillRound(dst, c.tile, rad, withAlpha(look.Accent, 35))
		}
		s.drawIcon(dst, look, a, c.tile.Inset(c.tile.Dx()*14/100))
		name := label.fit(a.Name, c.tile.Dx()+px(h, 12))
		ly := c.tile.Max.Y + px(h, 22)
		cx := (c.tile.Min.X + c.tile.Max.X) / 2
		label.draw(dst, name, cx+1, ly+1, withAlpha(look.Background, 55), true)
		label.draw(dst, name, cx, ly, look.Ink, true)
	}
	if np > 1 {
		dot := float64(px(h, 5))
		gap := float64(px(h, 22))
		cx := float64(area.Min.X+area.Max.X)/2 - gap*float64(np-1)/2
		cy := float64(area.Max.Y - px(h, 34))
		for i := 0; i < np; i++ {
			c := look.Track
			if i == page {
				c = look.Accent
			}
			fillCircle(dst, cx+gap*float64(i), cy, dot, c)
		}
	}
}

// drawIcon: the phone's icon from the kit, else the app's own, else the
// app's initial on an accent disc.
func (s *Shell) drawIcon(dst *image.RGBA, look *Look, a *App, r image.Rectangle) {
	if a == nil {
		return
	}
	if ic := s.icon(look, a, a.ID, r.Dx()); ic != nil {
		draw.Draw(dst, r, ic, image.Point{}, draw.Over)
		return
	}
	cx := float64(r.Min.X+r.Max.X) / 2
	cy := float64(r.Min.Y+r.Max.Y) / 2
	fillCircle(dst, cx, cy, float64(r.Dx())/2, look.Accent)
	ch, _ := utf8.DecodeRuneInString(a.Name)
	if ch == utf8.RuneError {
		return
	}
	t := textFace(s.kit, r.Dx()/2)
	t.draw(dst, string(ch), int(cx), int(cy), look.OnAccent, true)
}

func (s *Shell) icon(look *Look, a *App, id string, n int) *image.RGBA {
	k := iconKey{id, n}
	s.mu.Lock()
	ic, ok := s.icons[k]
	s.mu.Unlock()
	if ok {
		return ic
	}
	src := look.Icons[id]
	if src == nil && a != nil {
		src = a.Icon
	}
	ic = scaled(src, n)
	s.mu.Lock()
	s.icons[k] = ic
	s.mu.Unlock()
	return ic
}

// drawHouse is the home glyph for a pack with no home icon.
func drawHouse(dst *image.RGBA, r image.Rectangle, c color.NRGBA) {
	w := r.Dx()
	cx := r.Min.X + w/2
	top := r.Min.Y + w*18/100
	mid := r.Min.Y + w*48/100
	for y := top; y < mid; y++ {
		half := (y - top) * (w * 36 / 100) / max(mid-top, 1)
		fill(dst, image.Rect(cx-half, y, cx+half, y+1), c)
	}
	fillRound(dst, image.Rect(r.Min.X+w*24/100, mid, r.Max.X-w*24/100, r.Max.Y-w*16/100), w/16, c)
}

func (a *App) paint(w, h int) *image.RGBA {
	if a.buf == nil || a.buf.Rect.Dx() != w || a.buf.Rect.Dy() != h {
		a.buf = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	if a.draw != nil {
		a.draw(a.buf)
	}
	return a.buf
}

// ---- touch: action 0 up, 1 down, 2 move, in canvas space

// Touches is Touch from a head unit that reports every finger. pts is id, x,
// y for each finger on the glass, the one this is about included; index is
// the one that came down (action 1) or lifted (0). The rail, the home screen,
// banners and one-finger apps follow the first finger down and ignore the
// rest. An app that takes fingers, if that is where the first one landed, is
// given all of them until the last one lifts.
func (s *Shell) Touches(pts []int32, action, index int) {
	n := len(pts) / 3
	if n < 1 {
		return
	}
	if index < 0 || index >= n {
		index = 0
	}
	s.mu.Lock()
	s.fingers = true
	first := action == 1 && n == 1
	if first {
		s.lead, s.grab = pts[0], nil
	}
	lead := s.lead
	rw := railWidth(s.w, s.h)
	s.mu.Unlock()
	if first {
		// Finds out whose gesture this is, and tells everything but a
		// finger-taking app itself.
		s.Touch(int(pts[1]), int(pts[2]), 1)
	}
	s.mu.Lock()
	grab := s.grab
	if grab != nil && action == 0 && n == 1 {
		s.grab = nil
	}
	s.mu.Unlock()
	if grab != nil {
		in := append([]int32(nil), pts...)
		for i := 0; i < n; i++ {
			in[i*3+1] -= int32(rw)
		}
		grab.touches(in, action, index)
		return
	}
	if first {
		return
	}
	at := index
	if action == 2 {
		at = -1
		for i := 0; i < n; i++ {
			if pts[i*3] == lead {
				at = i
			}
		}
	}
	if at < 0 || pts[at*3] != lead {
		return
	}
	s.Touch(int(pts[at*3+1]), int(pts[at*3+2]), action)
}

func (s *Shell) Touch(x, y, action int) {
	if s.tapBanner(x, y, action, time.Now()) {
		return
	}
	s.mu.Lock()
	w, h := s.w, s.h
	fg := s.fg
	s.mu.Unlock()
	rw := railWidth(w, h)

	if action == 1 {
		s.mu.Lock()
		s.down, s.swiping, s.downX, s.downY = true, false, x, y
		s.pressed = ""
		s.mu.Unlock()
		if x < rw {
			s.mu.Lock()
			s.pressed = "rail:" + s.railHit(x, y)
			s.mu.Unlock()
			return
		}
		if fg == "" {
			if id := s.cellHit(x, y); id != "" {
				s.mu.Lock()
				s.pressed = "app:" + id
				s.mu.Unlock()
			}
		}
	}

	s.mu.Lock()
	startedInRail := s.downX < rw
	s.mu.Unlock()
	if startedInRail {
		if action == 0 {
			s.mu.Lock()
			hit := s.railHit(x, y)
			was := s.pressed
			s.pressed, s.down = "", false
			s.mu.Unlock()
			if hit != "" && was == "rail:"+hit {
				if hit == "home" {
					s.goHome()
				} else {
					s.open(hit)
				}
			}
		}
		return
	}

	if fg != "" {
		a := s.app(fg)
		if a == nil {
			return
		}
		s.mu.Lock()
		whole := s.fingers && a.touches != nil
		if whole && action == 1 {
			s.grab = a
		}
		s.mu.Unlock()
		// Touches hands such an app the fingers itself.
		if !whole && a.touch != nil {
			a.touch(x-rw, y, action)
		}
		return
	}

	switch action {
	case 2:
		s.mu.Lock()
		if abs(x-s.downX) > px(h, 24) {
			s.swiping = true
			s.pressed = ""
		}
		s.mu.Unlock()
	case 0:
		s.mu.Lock()
		dx := x - s.downX
		swiping := s.swiping
		was := s.pressed
		s.pressed, s.down, s.swiping = "", false, false
		n := len(s.apps)
		s.mu.Unlock()
		if swiping && abs(dx) > (w-rw)/8 {
			_, cols, rows := grid(image.Rect(rw, 0, w, h), h)
			np := pages(n, cols*rows)
			s.mu.Lock()
			if dx < 0 && s.page < np-1 {
				s.page++
			} else if dx > 0 && s.page > 0 {
				s.page--
			}
			s.mu.Unlock()
			return
		}
		if id := s.cellHit(x, y); id != "" && was == "app:"+id {
			s.open(id)
		}
	}
}

func (s *Shell) railHit(x, y int) string {
	home, slots := railSlots(s.w, s.h, len(s.recent))
	pt := image.Pt(x, y)
	if pt.In(home.Inset(-railSlack(s.h))) {
		return "home"
	}
	for i, r := range slots {
		if pt.In(r.Inset(-railSlack(s.h))) {
			return s.recent[i]
		}
	}
	return ""
}

func railSlack(h int) int { return px(h, 7) }

func (s *Shell) cellHit(x, y int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	rw := railWidth(s.w, s.h)
	area := image.Rect(rw, 0, s.w, s.h)
	_, cols, rows := grid(area, s.h)
	per := cols * rows
	start := s.page * per
	if start >= len(s.apps) {
		return ""
	}
	slice := s.apps[start:min(start+per, len(s.apps))]
	for i, c := range cells(area, s.h, len(slice)) {
		if image.Pt(x, y).In(c.hit) {
			return slice[i].ID
		}
	}
	return ""
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// ---- apps

const maxRecent = 6

func (s *Shell) goHome() {
	s.mu.Lock()
	prev := s.fg
	s.fg = ""
	s.mu.Unlock()
	if a := s.app(prev); a != nil {
		s.pauseApp(a)
	}
}

func (s *Shell) open(id string) {
	s.mu.Lock()
	a, ok := s.byID[id]
	if !ok {
		s.mu.Unlock()
		return
	}
	prev := s.fg
	s.fg = id
	rec := []string{id}
	for _, r := range s.recent {
		if r != id && len(rec) < maxRecent {
			rec = append(rec, r)
		}
	}
	s.recent = rec
	s.mu.Unlock()
	if prev != "" && prev != id {
		if p := s.app(prev); p != nil {
			s.pauseApp(p)
		}
	}
	s.resumeApp(a)
}

func (s *Shell) resumeApp(a *App) {
	if a == nil || a.resumed {
		return
	}
	if a.resume != nil {
		a.resume()
	}
	a.resumed = true
}

func (s *Shell) pauseApp(a *App) {
	if a == nil || !a.resumed {
		return
	}
	if a.pause != nil {
		a.pause()
	}
	a.resumed = false
}

func (s *Shell) app(id string) *App {
	if id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byID[id]
}
