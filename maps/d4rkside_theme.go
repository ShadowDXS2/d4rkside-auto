// D4RKSIDE's addition to cargadgetd_app_maps (MIT), dropped into its tree by
// device/cheetah/58-auto.sh: the map wears the phone's theme.
//
// The colours come from the kit D4RKSHELL writes on every theme change
// (~/.cache/d4rkside/car/palette.json, shell/crates/comp/src/carkit.rs):
// land is the backdrop, buildings a surface, roads the theme's neutrals
// (brighter by importance), water and parks the backdrop leaning blue and
// green. The route and the car arrow are the accent. A changed kit drops
// the tile cache (it holds geometry with colour baked in) and the plates
// rebuild from local tiles.
//
// Also the credit the OpenMapTiles/OpenStreetMap data asks for, bottom right.

package main

import (
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type d4rkPalette struct {
	Mode       string `json:"mode"`
	Dark       bool   `json:"dark"`
	Background string `json:"background"`
	Surface    string `json:"surface"`
	SurfaceHi  string `json:"surface_high"`
	Track      string `json:"track"`
	Outline    string `json:"outline"`
	Ink        string `json:"ink"`
	DimInk     string `json:"dim_ink"`
	Accent     string `json:"accent"`
	OnAccent   string `json:"on_accent"`
	AccentSoft string `json:"accent_soft"`
	Radius     int    `json:"radius"`
	Font       string `json:"font"`
}

// d4Look is the theme for D4RKSIDE's own controls on the map
// (d4rkside_ui.go): the phone's palette, radius and font.
type d4Look struct {
	dark                                     bool
	bg, surface, high, track, outline        color.NRGBA
	ink, dim, accent, onAccent, accentSoft   color.NRGBA
	radius                                   int
	font                                     string
}

var d4look = d4Look{
	dark: true, bg: color.NRGBA{12, 13, 17, 255}, surface: color.NRGBA{26, 28, 34, 255},
	high: color.NRGBA{36, 39, 47, 255}, track: color.NRGBA{51, 55, 65, 255}, outline: color.NRGBA{80, 85, 98, 255},
	ink: color.NRGBA{226, 230, 238, 255}, dim: color.NRGBA{140, 147, 161, 255}, accent: color.NRGBA{91, 141, 239, 255},
	onAccent: color.NRGBA{255, 255, 255, 255}, accentSoft: color.NRGBA{29, 41, 66, 255}, radius: 16,
}

func d4Theme() d4Look {
	d4rkMu.Lock()
	defer d4rkMu.Unlock()
	return d4look
}

var d4rkMu sync.Mutex
var d4rkInk = colFG

func d4rkKit() string {
	if d := os.Getenv("D4RKSIDE_CAR_KIT"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "d4rkside", "car")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "d4rkside", "car")
}

func d4rkHex(s string, def color.NRGBA) color.NRGBA {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	v, err := strconv.ParseUint(s, 16, 32)
	if len(s) != 6 || err != nil {
		return def
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

func d4rkMix(a, b color.NRGBA, t float64) color.NRGBA {
	m := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return color.NRGBA{R: m(a.R, b.R), G: m(a.G, b.G), B: m(a.B, b.B), A: 255}
}

// d4rkApply sets the map's colours from a palette.
func d4rkApply(p d4rkPalette) {
	dark := p.Mode != "light"
	bg := d4rkHex(p.Background, colLand)
	surface := d4rkHex(p.Surface, colBldg)
	high := d4rkHex(p.SurfaceHi, surface)
	track := d4rkHex(p.Track, colRoadMinor)
	accent := d4rkHex(p.Accent, colRoadMajor)
	ink := d4rkHex(p.Ink, colFG)
	water := color.NRGBA{R: 0x3a, G: 0x78, B: 0xd8, A: 255}
	green := color.NRGBA{R: 0x3c, G: 0x9a, B: 0x50, A: 255}
	lean := 0.22
	if !dark {
		lean = 0.30
	}

	outline := d4rkHex(p.Outline, colRoadMid)
	d4rkMu.Lock()
	defer d4rkMu.Unlock()
	colLand = bg
	colBldg = surface
	if !dark {
		colBldg = high
	}
	colWater = d4rkMix(bg, water, lean)
	colPark = d4rkMix(bg, green, lean*0.8)
	// Roads are the neutrals, brightest for the biggest; the accent is kept
	// for what matters while driving: the route and the car.
	colRoadMinor = track
	colRoadMid = outline
	colRoadMajor = d4rkMix(outline, ink, 0.45)
	colRoute = accent
	colLime = accent
	colArrowEdge = bg
	colFG = ink
	d4rkInk = ink
	radius := p.Radius
	if radius <= 0 || radius > 64 {
		radius = 16
	}
	d4look = d4Look{
		dark: dark, bg: bg, surface: surface, high: high, track: track, outline: outline,
		ink: ink, dim: d4rkHex(p.DimInk, d4look.dim), accent: accent,
		onAccent: d4rkHex(p.OnAccent, d4look.onAccent), accentSoft: d4rkHex(p.AccentSoft, d4look.accentSoft),
		radius: radius, font: p.Font,
	}
}

func d4rkLoad() (time.Time, bool) {
	path := filepath.Join(d4rkKit(), "palette.json")
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, false
	}
	var p d4rkPalette
	if json.Unmarshal(raw, &p) != nil {
		return time.Time{}, false
	}
	d4rkApply(p)
	return info.ModTime(), true
}

func init() {
	stamp, _ := d4rkLoad()
	go func() {
		for range time.Tick(2 * time.Second) {
			info, err := os.Stat(filepath.Join(d4rkKit(), "palette.json"))
			if err != nil || info.ModTime().Equal(stamp) {
				continue
			}
			if at, ok := d4rkLoad(); ok {
				stamp = at
				liveAtlas.drop()
			}
		}
	}()
}

// d4rkCredit is the data's attribution, bottom right of the map.
func d4rkCredit(dst *image.RGBA) {
	if dst == nil {
		return
	}
	const credit = "(c) OpenMapTiles (c) OpenStreetMap contributors"
	b := dst.Bounds()
	d4rkMu.Lock()
	ink := d4rkInk
	bg := colLand
	d4rkMu.Unlock()
	ink.A = 200
	w := len(credit)*7 + 12
	r := image.Rect(b.Max.X-w-6, b.Max.Y-24, b.Max.X-6, b.Max.Y-6)
	bg.A = 170
	fillRect(dst, r, bg)
	drawString(dst, credit, r.Min.X+6, r.Min.Y+3, 1, ink, false)
}
