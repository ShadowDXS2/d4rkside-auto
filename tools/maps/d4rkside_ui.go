// D4RKSIDE's addition to cargadgetd_app_maps (MIT): search, route preview
// and the end-of-route control on the car's map, in the phone's theme.
// Everything behind them is d4rkside-mapsd (D4RKSIDE-Linux's apps/maps/mapsd) on the
// session's runtime socket; turn-by-turn on the map's own maneuver plate
// comes through nav/zz_d4rkside.go.
//
// Typing is off while the car moves: categories stay, the keyboard waits
// for the car to stop.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"github.com/mrcyjanek/cargadgetd_app_maps/d4font/opentype"
)

// ---- the service

func d4Sock() string {
	if p := os.Getenv("D4RKSIDE_MAPS_SOCK"); p != "" {
		return p
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		run = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return filepath.Join(run, "d4rkside-maps.sock")
}

var d4http = &http.Client{
	Timeout: 4 * time.Second,
	Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", d4Sock())
	}},
}

func d4get(path string, q url.Values, out any) error {
	resp, err := d4http.Get("http://maps" + path + "?" + q.Encode())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

type d4Result struct {
	Name   string  `json:"name"`
	Detail string  `json:"detail"`
	Kind   string  `json:"kind"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Dist   string  `json:"dist"`
}

type d4Trip struct {
	State       string `json:"state"`
	Error       string `json:"error"`
	Destination string `json:"destination"`
	DestDist    string `json:"destDist"`
	DestTime    string `json:"destTime"`
	DestEta     string `json:"destEta"`
	Via         string `json:"via"`
}

// ---- state

const d4ParkedKmh = 8

type d4UI struct {
	mu        sync.Mutex
	searching bool
	query     string
	results   []d4Result
	building  bool
	asked     string
	askedAt   time.Time
	trip      d4Trip
	tripAt    time.Time
	polling   bool
	down      string // the control a finger went down on
	errUntil  time.Time
	errText   string
	faces     map[int]font.Face
	fontPath  string
	ttf       *opentype.Font
	hits      []d4Hit

	// The map under fingers (d4rkside_touch.go).
	shown          time.Time // the zoom keys are up until then
	keyAt          time.Time // when a zoom key went down
	lastDraw       time.Time
	lastH          int
	glideLeft      float64 // levels of a tap's zoom still to go
	glideX, glideY float64
	pendZoom       float64 // a one-finger zoom since the last frame
	pendX, pendY   float64
	letGo          bool
	onMap          bool // a finger is down on the map and has not moved
	downAt         time.Time
	downX, downY   int
	tapAt          time.Time // the last tap on the map, for a second one
	tapX, tapY     int
	dbl, dblMoved  bool // the second tap is down; it has become a drag
	dblY           int
	onChrome       bool // the finger went down on the app's own card
	onOurs         bool // or on one of these controls
}

type d4Hit struct {
	r  image.Rectangle
	id string
}

var d4ui = &d4UI{faces: map[int]font.Face{}}

var d4Categories = []string{"Gas", "Charging", "Food", "Coffee", "Parking", "Groceries", "Hospital", "Pharmacy", "Hotel", "Rest area"}

func (u *d4UI) pollTrip(now time.Time) d4Trip {
	u.mu.Lock()
	t := u.trip
	due := now.Sub(u.tripAt) > time.Second && !u.polling
	if due {
		u.polling = true
		u.tripAt = now
	}
	u.mu.Unlock()
	if due {
		go func() {
			var tr d4Trip
			err := d4get("/trip", nil, &tr)
			u.mu.Lock()
			u.polling = false
			if err != nil {
				tr = d4Trip{State: "down"}
			}
			if tr.State == "error" && tr.Error != "" && u.trip.State != "error" {
				u.errText, u.errUntil = tr.Error, time.Now().Add(6*time.Second)
			}
			u.trip = tr
			u.mu.Unlock()
		}()
	}
	return t
}

func (u *d4UI) search(q string, lat, lon float64) {
	u.mu.Lock()
	u.asked, u.askedAt = q, time.Now()
	u.mu.Unlock()
	go func() {
		time.Sleep(250 * time.Millisecond)
		u.mu.Lock()
		if u.asked != q {
			u.mu.Unlock()
			return
		}
		u.mu.Unlock()
		v := url.Values{"q": {q}, "limit": {"8"}}
		if lat != 0 || lon != 0 {
			v.Set("lat", fmt.Sprintf("%.6f", lat))
			v.Set("lon", fmt.Sprintf("%.6f", lon))
		}
		var out struct {
			Results  []d4Result `json:"results"`
			Building bool       `json:"building"`
		}
		err := d4get("/search", v, &out)
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.asked != q {
			return
		}
		if err != nil {
			u.results, u.building = nil, false
			u.errText, u.errUntil = "Maps service is not running", time.Now().Add(5*time.Second)
			return
		}
		u.results, u.building = out.Results, out.Building
	}()
}

func (u *d4UI) send(path string, v url.Values) {
	go func() {
		var tr d4Trip
		if d4get(path, v, &tr) == nil {
			u.mu.Lock()
			u.trip, u.tripAt = tr, time.Now()
			u.mu.Unlock()
		}
	}()
}

// ---- drawing helpers (own names: the app has fillRect and drawString)

func d4blend(dst *image.RGBA, x, y int, c color.NRGBA, a float64) {
	if a <= 0 || !image.Pt(x, y).In(dst.Rect) {
		return
	}
	a *= float64(c.A) / 255
	if a > 1 {
		a = 1
	}
	i := dst.PixOffset(x, y)
	p := dst.Pix[i : i+4 : i+4]
	k := 1 - a
	p[0] = uint8(float64(c.R)*a + float64(p[0])*k + 0.5)
	p[1] = uint8(float64(c.G)*a + float64(p[1])*k + 0.5)
	p[2] = uint8(float64(c.B)*a + float64(p[2])*k + 0.5)
	p[3] = 255
}

func d4fill(dst *image.RGBA, r image.Rectangle, c color.NRGBA) {
	r = r.Intersect(dst.Rect)
	if r.Empty() {
		return
	}
	op := draw.Over
	if c.A == 255 {
		op = draw.Src
	}
	draw.Draw(dst, r, &image.Uniform{C: c}, image.Point{}, op)
}

func d4round(dst *image.RGBA, r image.Rectangle, rad int, c color.NRGBA) {
	if r.Empty() {
		return
	}
	if m := min(r.Dx(), r.Dy()) / 2; rad > m {
		rad = m
	}
	if rad <= 0 {
		d4fill(dst, r, c)
		return
	}
	d4fill(dst, image.Rect(r.Min.X, r.Min.Y+rad, r.Max.X, r.Max.Y-rad), c)
	d4fill(dst, image.Rect(r.Min.X+rad, r.Min.Y, r.Max.X-rad, r.Min.Y+rad), c)
	d4fill(dst, image.Rect(r.Min.X+rad, r.Max.Y-rad, r.Max.X-rad, r.Max.Y), c)
	R := float64(rad)
	corner := func(x0, y0 int, cx, cy float64) {
		for y := y0; y < y0+rad; y++ {
			for x := x0; x < x0+rad; x++ {
				cov := R - math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) + 0.5
				d4blend(dst, x, y, c, math.Min(cov, 1))
			}
		}
	}
	corner(r.Min.X, r.Min.Y, float64(r.Min.X+rad), float64(r.Min.Y+rad))
	corner(r.Max.X-rad, r.Min.Y, float64(r.Max.X-rad), float64(r.Min.Y+rad))
	corner(r.Min.X, r.Max.Y-rad, float64(r.Min.X+rad), float64(r.Max.Y-rad))
	corner(r.Max.X-rad, r.Max.Y-rad, float64(r.Max.X-rad), float64(r.Max.Y-rad))
}

func d4ring(dst *image.RGBA, cx, cy, rad, width float64, c color.NRGBA) {
	for y := int(cy - rad - 2); y <= int(cy+rad+2); y++ {
		for x := int(cx - rad - 2); x <= int(cx+rad+2); x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			cov := math.Min(rad-d+0.5, d-(rad-width)+0.5)
			d4blend(dst, x, y, c, math.Min(cov, 1))
		}
	}
}

func d4line(dst *image.RGBA, x0, y0, x1, y1, w float64, c color.NRGBA) {
	minX, maxX := int(math.Min(x0, x1)-w-1), int(math.Max(x0, x1)+w+1)
	minY, maxY := int(math.Min(y0, y1)-w-1), int(math.Max(y0, y1)+w+1)
	dx, dy := x1-x0, y1-y0
	l := dx*dx + dy*dy
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			t := 0.0
			if l > 0 {
				t = math.Max(0, math.Min(1, ((px-x0)*dx+(py-y0)*dy)/l))
			}
			d := math.Hypot(px-(x0+t*dx), py-(y0+t*dy))
			d4blend(dst, x, y, c, math.Min(w/2-d+0.5, 1))
		}
	}
}

func (u *d4UI) face(px int, lk d4Look) font.Face {
	u.mu.Lock()
	defer u.mu.Unlock()
	if lk.font != u.fontPath {
		u.fontPath, u.ttf, u.faces = lk.font, nil, map[int]font.Face{}
		if raw, err := os.ReadFile(lk.font); err == nil {
			u.ttf, _ = opentype.Parse(raw)
		}
	}
	if f, ok := u.faces[px]; ok {
		return f
	}
	var f font.Face = basicfont.Face7x13
	if u.ttf != nil {
		if ff, err := opentype.NewFace(u.ttf, &opentype.FaceOptions{Size: float64(px), DPI: 72, Hinting: font.HintingFull}); err == nil {
			f = ff
		}
	}
	u.faces[px] = f
	return f
}

func d4width(f font.Face, s string) int { return font.MeasureString(f, s).Ceil() }

func d4fit(f font.Face, s string, max int) string {
	if d4width(f, s) <= max {
		return s
	}
	r := []rune(s)
	for len(r) > 0 {
		r = r[:len(r)-1]
		if c := strings.TrimSpace(string(r)) + "…"; d4width(f, c) <= max {
			return c
		}
	}
	return ""
}

// d4text puts s with its middle at cy; x is the left edge, or the centre.
func d4text(dst *image.RGBA, f font.Face, s string, x, cy int, c color.NRGBA, centred bool) {
	if s == "" {
		return
	}
	if centred {
		x -= d4width(f, s) / 2
	}
	m := f.Metrics()
	base := cy + (m.Ascent.Ceil()-m.Descent.Ceil())/2
	d := &font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: f, Dot: fixed.P(x, base)}
	d.DrawString(s)
}

func d4magnifier(dst *image.RGBA, cx, cy, s float64, c color.NRGBA) {
	d4ring(dst, cx-s*0.12, cy-s*0.12, s*0.32, s*0.1, c)
	d4line(dst, cx+s*0.12, cy+s*0.12, cx+s*0.4, cy+s*0.4, s*0.12, c)
}

func d4cross(dst *image.RGBA, cx, cy, s float64, c color.NRGBA) {
	d4line(dst, cx-s/2, cy-s/2, cx+s/2, cy+s/2, s*0.16, c)
	d4line(dst, cx-s/2, cy+s/2, cx+s/2, cy-s/2, s*0.16, c)
}

func d4back(dst *image.RGBA, cx, cy, s float64, c color.NRGBA) {
	d4line(dst, cx-s/2, cy, cx+s/2, cy, s*0.14, c)
	d4line(dst, cx-s/2, cy, cx-s*0.1, cy-s*0.4, s*0.14, c)
	d4line(dst, cx-s/2, cy, cx-s*0.1, cy+s*0.4, s*0.14, c)
}

// ---- the overlay

func (u *d4UI) hit(r image.Rectangle, id string) {
	u.hits = append(u.hits, d4Hit{r, id})
}

func d4carState(m *mapsPlugin) (lat, lon, kmh float64, have bool) {
	m.d.mu.Lock()
	defer m.d.mu.Unlock()
	f := m.d.fix
	if f.HasSpeed {
		kmh = float64(f.Kmh)
	}
	return f.Lat, f.Lon, kmh, f.HasPos
}

// d4rkOverlay draws the controls over the map. Called last in draw.
func d4rkOverlay(m *mapsPlugin, dst *image.RGBA) {
	if dst == nil {
		return
	}
	u := d4ui
	lk := d4Theme()
	now := time.Now()
	trip := u.pollTrip(now)
	b := dst.Bounds()
	h := b.Dy()
	px := func(v float64) int { return int(v*float64(h)/720 + 0.5) }
	u.mu.Lock()
	u.hits = u.hits[:0]
	searching, query, results, building := u.searching, u.query, u.results, u.building
	down := u.down
	errText := ""
	if now.Before(u.errUntil) {
		errText = u.errText
	}
	u.mu.Unlock()
	lat, lon, kmh, have := d4carState(m)
	// Where the sun is depends on where the car is. Kept in memory, for
	// that sum and nothing else.
	d4sky.note(lat, lon, have)
	rad := func(size int) int { return lk.radius * size / 64 }
	shadow := color.NRGBA{A: 70}
	lit := func(id string, c color.NRGBA) color.NRGBA {
		if down == id {
			return d4mix(c, lk.accent, 0.25)
		}
		return c
	}

	if searching {
		u.drawSearch(dst, lk, px, rad, lit, query, results, building, kmh)
		return
	}
	// Which way the car faces, over the map whatever else is up.
	d4compass(m, u, dst, lk, px)
	d4dash(m, u, dst, lk, px, lit, trip.State, now)
	d4controls(m, u, dst, lk, px, lit, trip.State, now)

	switch trip.State {
	case "preview", "routing", "error":
		if trip.State == "error" && errText == "" {
			break
		}
		cw := min(px(470), b.Dx()-px(32))
		ch := px(226)
		card := image.Rect(b.Min.X+px(16), b.Max.Y-px(16)-ch, b.Min.X+px(16)+cw, b.Max.Y-px(16))
		d4round(dst, card.Add(image.Pt(0, px(3))), rad(px(64)), shadow)
		d4round(dst, card, rad(px(64)), lk.surface)
		title := u.face(px(28), lk)
		body := u.face(px(21), lk)
		x := card.Min.X + px(24)
		room := cw - px(48)
		switch trip.State {
		case "routing":
			d4text(dst, title, d4fit(title, trip.Destination, room), x, card.Min.Y+px(44), lk.ink, false)
			d4text(dst, body, "Finding a route…", x, card.Min.Y+px(84), lk.dim, false)
		case "error":
			d4text(dst, title, "No route", x, card.Min.Y+px(44), lk.ink, false)
			d4text(dst, body, d4fit(body, errText, room), x, card.Min.Y+px(84), lk.dim, false)
		default:
			d4text(dst, title, d4fit(title, trip.Destination, room), x, card.Min.Y+px(44), lk.ink, false)
			d4text(dst, u.face(px(26), lk), trip.DestTime+"  ·  "+trip.DestDist, x, card.Min.Y+px(86), lk.accent, false)
			if trip.Via != "" {
				d4text(dst, body, d4fit(body, "via "+trip.Via+"  ·  arrive "+trip.DestEta, room), x, card.Min.Y+px(118), lk.dim, false)
			}
		}
		by := card.Max.Y - px(20) - px(52)
		if trip.State == "preview" {
			start := image.Rect(x, by, x+px(190), by+px(52))
			d4round(dst, start, px(26), lit("start", lk.accent))
			d4text(dst, u.face(px(23), lk), "Start", (start.Min.X+start.Max.X)/2, (start.Min.Y+start.Max.Y)/2, lk.onAccent, true)
			u.hit(start, "start")
		}
		cancel := image.Rect(card.Max.X-px(24)-px(150), by, card.Max.X-px(24), by+px(52))
		d4round(dst, cancel, px(26), lit("cancel", lk.high))
		d4text(dst, u.face(px(23), lk), "Cancel", (cancel.Min.X+cancel.Max.X)/2, (cancel.Min.Y+cancel.Max.Y)/2, lk.ink, true)
		u.hit(cancel, "cancel")
		return
	case "navigating", "arrived":
		end := image.Rect(b.Min.X+px(16), b.Max.Y-px(16)-px(60), b.Min.X+px(16)+px(140), b.Max.Y-px(16))
		d4round(dst, end.Add(image.Pt(0, px(3))), px(30), shadow)
		d4round(dst, end, px(30), lit("end", lk.surface))
		d4cross(dst, float64(end.Min.X+px(34)), float64((end.Min.Y+end.Max.Y)/2), float64(px(18)), lk.ink)
		d4text(dst, u.face(px(23), lk), "End", end.Min.X+px(58), (end.Min.Y+end.Max.Y)/2, lk.ink, false)
		u.hit(end, "end")
		return
	}

	// Idle: the search pill.
	pill := image.Rect(b.Min.X+px(16), b.Min.Y+px(16), b.Min.X+px(16)+px(210), b.Min.Y+px(16)+px(64))
	d4round(dst, pill.Add(image.Pt(0, px(3))), px(32), shadow)
	d4round(dst, pill, px(32), lit("open", lk.surface))
	d4magnifier(dst, float64(pill.Min.X+px(38)), float64((pill.Min.Y+pill.Max.Y)/2), float64(px(30)), lk.accent)
	d4text(dst, u.face(px(24), lk), "Search", pill.Min.X+px(66), (pill.Min.Y+pill.Max.Y)/2, lk.ink, false)
	u.hit(pill, "open")
	if errText != "" {
		f := u.face(px(19), lk)
		t := image.Rect(pill.Min.X, pill.Max.Y+px(10), pill.Min.X+d4width(f, errText)+px(32), pill.Max.Y+px(54))
		d4round(dst, t, px(22), lk.high)
		d4text(dst, f, errText, t.Min.X+px(16), (t.Min.Y+t.Max.Y)/2, lk.ink, false)
	}
}

func d4mix(a, b color.NRGBA, t float64) color.NRGBA {
	m := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return color.NRGBA{m(a.R, b.R), m(a.G, b.G), m(a.B, b.B), a.A}
}

var d4Keys = []string{"1234567890", "qwertyuiop", "asdfghjkl", "zxcvbnm<"}

func (u *d4UI) drawSearch(dst *image.RGBA, lk d4Look, px func(float64) int, rad func(int) int,
	lit func(string, color.NRGBA) color.NRGBA, query string, results []d4Result, building bool, kmh float64) {
	b := dst.Bounds()
	sheetW := min(px(560), b.Dx()*52/100)
	sheet := image.Rect(b.Min.X, b.Min.Y, b.Min.X+sheetW, b.Max.Y)
	d4fill(dst, sheet, lk.surface)
	d4fill(dst, image.Rect(sheet.Max.X, sheet.Min.Y, sheet.Max.X+1, sheet.Max.Y), d4mix(lk.outline, lk.surface, 0.5))

	// The field.
	back := image.Rect(sheet.Min.X+px(12), px(16), sheet.Min.X+px(12)+px(64), px(16)+px(64))
	d4round(dst, back, px(32), lit("back", lk.surface))
	d4back(dst, float64((back.Min.X+back.Max.X)/2), float64((back.Min.Y+back.Max.Y)/2), float64(px(26)), lk.ink)
	u.hit(back, "back")
	field := image.Rect(back.Max.X+px(8), px(16), sheet.Max.X-px(16), px(16)+px(64))
	d4round(dst, field, px(32), lk.high)
	ff := u.face(px(24), lk)
	if query == "" {
		d4text(dst, ff, "Search places or addresses", field.Min.X+px(22), (field.Min.Y+field.Max.Y)/2, lk.dim, false)
	} else {
		shown := d4fit(ff, query, field.Dx()-px(90))
		d4text(dst, ff, shown, field.Min.X+px(22), (field.Min.Y+field.Max.Y)/2, lk.ink, false)
		cx := field.Min.X + px(22) + d4width(ff, shown) + px(3)
		d4fill(dst, image.Rect(cx, field.Min.Y+px(18), cx+px(2), field.Max.Y-px(18)), lk.accent)
		clear := image.Rect(field.Max.X-px(60), field.Min.Y, field.Max.X, field.Max.Y)
		d4cross(dst, float64((clear.Min.X+clear.Max.X)/2), float64((clear.Min.Y+clear.Max.Y)/2), float64(px(16)), lk.dim)
		u.hit(clear, "clear")
	}

	top := field.Max.Y + px(16)
	if query == "" {
		// Categories, two columns.
		cf := u.face(px(22), lk)
		cw := (sheetW - px(16)*3) / 2
		chH := px(66)
		for i, c := range d4Categories {
			col, row := i%2, i/2
			r := image.Rect(sheet.Min.X+px(16)+col*(cw+px(16)), top+row*(chH+px(12)), sheet.Min.X+px(16)+col*(cw+px(16))+cw, top+row*(chH+px(12))+chH)
			if r.Max.Y > b.Max.Y-px(8) {
				break
			}
			id := "cat:" + c
			d4round(dst, r, rad(chH), lit(id, lk.high))
			d4magnifier(dst, float64(r.Min.X+px(32)), float64((r.Min.Y+r.Max.Y)/2), float64(px(22)), lk.accent)
			d4text(dst, cf, c, r.Min.X+px(58), (r.Min.Y+r.Max.Y)/2, lk.ink, false)
			u.hit(r, id)
		}
	} else {
		nf := u.face(px(24), lk)
		df := u.face(px(19), lk)
		rowH := px(84)
		if len(results) == 0 {
			msg := "No matches"
			if building {
				msg = "Search is being prepared — a few minutes, once"
			}
			d4text(dst, df, msg, sheet.Min.X+px(28), top+px(36), lk.dim, false)
		}
		for i, r := range results {
			row := image.Rect(sheet.Min.X+px(8), top+i*rowH, sheet.Max.X-px(8), top+(i+1)*rowH)
			if row.Max.Y > b.Max.Y-px(4) {
				break
			}
			id := fmt.Sprintf("res:%d", i)
			if lit(id, lk.surface) != lk.surface {
				d4round(dst, row, rad(rowH), lk.accentSoft)
			}
			room := row.Dx() - px(40)
			d4text(dst, nf, d4fit(nf, r.Name, room), row.Min.X+px(20), row.Min.Y+px(30), lk.ink, false)
			detail := r.Detail
			if r.Dist != "" {
				if detail != "" {
					detail += "  ·  "
				}
				detail += r.Dist
			}
			d4text(dst, df, d4fit(df, detail, room), row.Min.X+px(20), row.Min.Y+px(60), lk.dim, false)
			if i < len(results)-1 {
				d4fill(dst, image.Rect(row.Min.X+px(20), row.Max.Y-1, row.Max.X-px(20), row.Max.Y), d4mix(lk.outline, lk.surface, 0.6))
			}
			u.hit(row, id)
		}
	}

	// The keyboard, beside the sheet, or why there is none.
	area := image.Rect(sheet.Max.X+px(16), b.Min.Y+px(16), b.Max.X-px(16), b.Max.Y-px(16))
	if kmh > d4ParkedKmh {
		note := image.Rect(area.Min.X, area.Max.Y-px(120), area.Max.X, area.Max.Y)
		d4round(dst, note, rad(px(64)), lk.surface)
		f := u.face(px(22), lk)
		d4text(dst, f, d4fit(f, "Typing is off while the car is moving", note.Dx()-px(40)), note.Min.X+px(24), note.Min.Y+px(44), lk.ink, false)
		d4text(dst, u.face(px(19), lk), d4fit(f, "Pick a category, or search when stopped", note.Dx()-px(40)), note.Min.X+px(24), note.Min.Y+px(82), lk.dim, false)
		return
	}
	keyH := px(70)
	gap := px(8)
	rows := len(d4Keys) + 1
	kb := image.Rect(area.Min.X, area.Max.Y-rows*keyH-(rows-1)*gap-px(24), area.Max.X, area.Max.Y)
	d4round(dst, kb, rad(px(64)), d4mix(lk.surface, lk.bg, 0.3))
	inner := kb.Inset(px(12))
	kf := u.face(px(26), lk)
	cols := 10
	kw := (inner.Dx() - (cols-1)*gap) / cols
	for ri, row := range d4Keys {
		keys := []rune(row)
		y := inner.Min.Y + ri*(keyH+gap)
		x := inner.Min.X + (inner.Dx()-(len(keys)*kw+(len(keys)-1)*gap))/2
		for _, k := range keys {
			r := image.Rect(x, y, x+kw, y+keyH)
			id := "key:" + string(k)
			c := lk.high
			if k == '<' {
				c = lk.track
			}
			d4round(dst, r, rad(keyH)/2+px(4), lit(id, c))
			if k == '<' {
				d4back(dst, float64((r.Min.X+r.Max.X)/2), float64((r.Min.Y+r.Max.Y)/2), float64(px(24)), lk.ink)
			} else {
				d4text(dst, kf, string(k), (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2, lk.ink, true)
			}
			u.hit(r, id)
			x += kw + gap
		}
	}
	y := inner.Min.Y + len(d4Keys)*(keyH+gap)
	space := image.Rect(inner.Min.X+kw+gap, y, inner.Max.X-2*(kw+gap), y+keyH)
	d4round(dst, space, rad(keyH)/2+px(4), lit("key: ", lk.high))
	d4text(dst, u.face(px(20), lk), "space", (space.Min.X+space.Max.X)/2, (space.Min.Y+space.Max.Y)/2, lk.dim, true)
	u.hit(space, "key: ")
	gobtn := image.Rect(space.Max.X+gap, y, inner.Max.X, y+keyH)
	d4round(dst, gobtn, rad(keyH)/2+px(4), lit("go", lk.accent))
	d4magnifier(dst, float64((gobtn.Min.X+gobtn.Max.X)/2), float64((gobtn.Min.Y+gobtn.Max.Y)/2), float64(px(30)), lk.onAccent)
	u.hit(gobtn, "go")
}

// d4rkTouch takes a touch meant for the controls. True: it was theirs.
func d4rkTouch(m *mapsPlugin, x, y, action int) bool {
	u := d4ui
	u.mu.Lock()
	searching := u.searching
	at := ""
	for i := len(u.hits) - 1; i >= 0; i-- {
		if image.Pt(x, y).In(u.hits[i].r) {
			at = u.hits[i].id
			break
		}
	}
	now := time.Now()
	pressed := ""
	switch action {
	case 1:
		u.down = at
		if at == "zin" || at == "zout" {
			pressed, u.keyAt = at, now
		}
	case 2:
		if u.down != at {
			u.down = ""
		}
	}
	tapped := ""
	if action == 0 {
		if u.down != "" && u.down == at {
			tapped = at
		}
		u.down = ""
	}
	if action == 1 {
		u.onChrome, u.onOurs = false, at != ""
	}
	onChrome, onOurs := u.onChrome, u.onOurs
	u.mu.Unlock()
	switch pressed {
	case "zin":
		u.glide(1, -1, -1)
	case "zout":
		u.glide(-1, -1, -1)
	}
	if tapped != "" {
		u.tap(m, tapped)
	}
	// While searching, the whole screen is the search; otherwise only the
	// controls, so the map still pans under a finger.
	// A finger that went down on a control stays that control's, wherever
	// it slides to.
	if searching || at != "" || onOurs {
		return true
	}
	// The app's own card and time left keep their touches.
	if action == 1 && m.d.chromeHits(x, y) {
		u.mu.Lock()
		u.onChrome = true
		u.mu.Unlock()
		return false
	}
	if onChrome {
		return false
	}
	return d4mapTouch(m, x, y, action, now)
}

func (u *d4UI) tap(m *mapsPlugin, id string) {
	lat, lon, _, have := d4carState(m)
	if !have {
		lat, lon = 0, 0
	}
	u.mu.Lock()
	q := u.query
	switch {
	case id == "open":
		u.searching, u.results = true, nil
	case id == "back":
		u.searching = false
	case id == "clear":
		u.query, u.results = "", nil
	case strings.HasPrefix(id, "cat:"):
		u.query = strings.TrimPrefix(id, "cat:")
		q = u.query
		u.mu.Unlock()
		u.search(q, lat, lon)
		return
	case strings.HasPrefix(id, "key:"):
		k := strings.TrimPrefix(id, "key:")
		if k == "<" {
			if _, n := utf8.DecodeLastRuneInString(u.query); n > 0 {
				u.query = u.query[:len(u.query)-n]
			}
		} else if len(u.query) < 60 {
			u.query += k
		}
		q = u.query
		u.mu.Unlock()
		if strings.TrimSpace(q) == "" {
			u.mu.Lock()
			u.results = nil
			u.mu.Unlock()
		} else {
			u.search(q, lat, lon)
		}
		return
	case id == "go":
		u.mu.Unlock()
		if strings.TrimSpace(q) != "" {
			u.search(q, lat, lon)
		}
		return
	case strings.HasPrefix(id, "res:"):
		var i int
		fmt.Sscanf(id, "res:%d", &i)
		if i < len(u.results) {
			r := u.results[i]
			u.searching = false
			u.trip = d4Trip{State: "routing", Destination: r.Name}
			u.mu.Unlock()
			v := url.Values{"name": {r.Name}, "lat": {fmt.Sprintf("%.6f", r.Lat)}, "lon": {fmt.Sprintf("%.6f", r.Lon)}}
			if have {
				v.Set("from_lat", fmt.Sprintf("%.6f", lat))
				v.Set("from_lon", fmt.Sprintf("%.6f", lon))
			}
			u.send("/preview", v)
			return
		}
	case id == "look":
		u.mu.Unlock()
		now := time.Now()
		d4sky.choose(d4NextLook(d4sky.asked(now)), now)
		// Now, and not at the next tick: a key that takes two seconds to
		// answer gets pressed twice.
		if d4rkSkyTurned(now) {
			liveAtlas.drop()
		}
		return
	case id == "follow":
		u.shown = time.Time{}
		u.mu.Unlock()
		d4follow(m.d)
		return
	case id == "start":
		u.mu.Unlock()
		u.send("/start", nil)
		return
	case id == "cancel", id == "end":
		u.trip = d4Trip{State: "idle"}
		u.mu.Unlock()
		u.send("/stop", nil)
		return
	}
	u.mu.Unlock()
}
