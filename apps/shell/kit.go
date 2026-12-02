package main

// The look, from the kit D4RKSHELL writes (D4RKSIDE-Linux's shell/crates/comp/src/carkit.rs):
// palette.json, icons/<id>.png, wallpaper.png and the font, in
// ~/.cache/d4rkside/car. Polled by mtime; a missing or broken kit is the
// built-in dark look, never a blank screen.

import (
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// Palette is palette.json.
type Palette struct {
	Mode         string   `json:"mode"`
	Dark         bool     `json:"dark"`
	Background   string   `json:"background"`
	Surface      string   `json:"surface"`
	SurfaceHigh  string   `json:"surface_high"`
	Track        string   `json:"track"`
	Outline      string   `json:"outline"`
	Ink          string   `json:"ink"`
	DimInk       string   `json:"dim_ink"`
	Accent       string   `json:"accent"`
	OnAccent     string   `json:"on_accent"`
	AccentSoft   string   `json:"accent_soft"`
	Radius       int      `json:"radius"`
	TileOpacity  int      `json:"tile_opacity"`
	PanelOpacity int      `json:"panel_opacity"`
	Font         string   `json:"font"`
	Wallpaper    string   `json:"wallpaper"`
	Icons        []string `json:"icons"`
}

// Look is the palette, parsed, plus what came with it.
type Look struct {
	Dark                                 bool
	Background, Surface, SurfaceHigh     color.NRGBA
	Track, Outline, Ink, DimInk          color.NRGBA
	Accent, OnAccent, AccentSoft         color.NRGBA
	Radius, TileOpacity, PanelOpacity    int
	Wallpaper                            *image.RGBA
	Icons                                map[string]*image.RGBA
	font                                 *opentype.Font
}

// builtin is the shell's dark look (darkshell_config::Look, dark mode,
// default accent), for a phone that has not written a kit yet.
func builtin() *Look {
	l, _ := parseLook(Palette{
		Dark: true, Background: "#0c0d11", Surface: "#1a1c22", SurfaceHigh: "#24272f",
		Track: "#33373f", Outline: "#505562", Ink: "#e2e6ee", DimInk: "#8c93a1",
		Accent: "#5b8def", OnAccent: "#ffffff", AccentSoft: "#1d2942",
		Radius: 16, TileOpacity: 60, PanelOpacity: 85,
	}, "")
	return l
}

func hexColour(s string, fallback color.NRGBA) color.NRGBA {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return fallback
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return fallback
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

func clampPct(v, fallback int) int {
	if v < 0 || v > 100 {
		return fallback
	}
	return v
}

// parseLook turns a palette into a look; dir is where its files are ("" for
// none). Colours that do not parse keep the built-in ones.
func parseLook(p Palette, dir string) (*Look, error) {
	def := color.NRGBA{A: 255}
	l := &Look{
		Dark:         p.Dark || p.Mode != "light",
		Background:   hexColour(p.Background, color.NRGBA{R: 0x0c, G: 0x0d, B: 0x11, A: 255}),
		Surface:      hexColour(p.Surface, color.NRGBA{R: 0x1a, G: 0x1c, B: 0x22, A: 255}),
		SurfaceHigh:  hexColour(p.SurfaceHigh, color.NRGBA{R: 0x24, G: 0x27, B: 0x2f, A: 255}),
		Track:        hexColour(p.Track, color.NRGBA{R: 0x33, G: 0x37, B: 0x41, A: 255}),
		Outline:      hexColour(p.Outline, color.NRGBA{R: 0x50, G: 0x55, B: 0x62, A: 255}),
		Ink:          hexColour(p.Ink, color.NRGBA{R: 0xe2, G: 0xe6, B: 0xee, A: 255}),
		DimInk:       hexColour(p.DimInk, color.NRGBA{R: 0x8c, G: 0x93, B: 0xa1, A: 255}),
		Accent:       hexColour(p.Accent, color.NRGBA{R: 0x5b, G: 0x8d, B: 0xef, A: 255}),
		OnAccent:     hexColour(p.OnAccent, color.NRGBA{R: 255, G: 255, B: 255, A: 255}),
		AccentSoft:   hexColour(p.AccentSoft, def),
		Radius:       p.Radius,
		TileOpacity:  clampPct(p.TileOpacity, 60),
		PanelOpacity: clampPct(p.PanelOpacity, 85),
		Icons:        map[string]*image.RGBA{},
	}
	if p.Mode == "light" {
		l.Dark = false
	}
	if l.Radius < 0 || l.Radius > 64 {
		l.Radius = 16
	}
	if dir == "" {
		return l, nil
	}
	for _, id := range p.Icons {
		if !safeName(id) {
			continue
		}
		if img := readPNG(filepath.Join(dir, "icons", id+".png")); img != nil {
			l.Icons[id] = img
		}
	}
	if p.Wallpaper != "" && safeName(strings.TrimSuffix(p.Wallpaper, ".png")) {
		l.Wallpaper = readPNG(filepath.Join(dir, p.Wallpaper))
	}
	if p.Font != "" {
		if raw, err := os.ReadFile(p.Font); err == nil {
			if f, err := opentype.Parse(raw); err == nil {
				l.font = f
			}
		}
	}
	return l, nil
}

// safeName keeps a file name from the kit inside the kit.
func safeName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return !strings.Contains(s, "..")
}

func readPNG(path string) *image.RGBA {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil
	}
	b := img.Bounds()
	if b.Dx() > 4096 || b.Dy() > 4096 {
		return nil
	}
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return rgba
}

// LoadKit reads dir/palette.json and what it names.
func LoadKit(dir string) (*Look, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "palette.json"))
	if err != nil {
		return nil, err
	}
	var p Palette
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return parseLook(p, dir)
}

func DefaultKitDir() string {
	if d := os.Getenv("D4RKSIDE_CAR_KIT"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "d4rkside", "car")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "d4rkside", "car")
}

// Status is status.json: the phone's status bar, for the rail.
type Status struct {
	Cellular *int   `json:"cellular"`
	Tech     string `json:"tech"`
	Carrier  string `json:"carrier"`
	Wifi     *int   `json:"wifi"`
	Battery  *int   `json:"battery"`
	Charging bool   `json:"charging"`
}

// readStatus is the phone's status, or the battery straight from sysfs when
// the shell has written none (the bars need the modem, which only it asks).
func readStatus(dir string) Status {
	var st Status
	if raw, err := os.ReadFile(filepath.Join(dir, "status.json")); err == nil && json.Unmarshal(raw, &st) == nil {
		return st
	}
	if raw, err := os.ReadFile("/sys/class/power_supply/battery/capacity"); err == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
			st.Battery = &v
		}
	}
	if raw, err := os.ReadFile("/sys/class/power_supply/battery/status"); err == nil {
		st.Charging = strings.TrimSpace(string(raw)) == "Charging"
	}
	return st
}

// Kit watches the kit directory and hands out the current look.
type Kit struct {
	status Status
	dir     string
	mu      sync.Mutex
	look    *Look
	stamp   time.Time
	checked time.Time
	loading bool
	gen     int
	faces   map[int]font.Face
}

const kitPoll = 2 * time.Second

func NewKit(dir string) *Kit {
	k := &Kit{dir: dir, look: builtin(), faces: map[int]font.Face{}}
	k.status = readStatus(dir)
	k.reload()
	return k
}

func (k *Kit) reload() {
	info, err := os.Stat(filepath.Join(k.dir, "palette.json"))
	if err != nil {
		return
	}
	l, err := LoadKit(k.dir)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.stamp = info.ModTime()
	if err == nil && l != nil {
		k.look = l
		k.faces = map[int]font.Face{}
		k.gen++
	}
}

// Look is the current look, and its generation (which changes on a reload,
// so anything cached from the last look can be thrown away).
func (k *Kit) Look(now time.Time) (*Look, int) {
	k.mu.Lock()
	if now.Sub(k.checked) >= kitPoll && !k.loading {
		k.checked = now
		k.loading = true
		go k.poll()
	}
	l, g := k.look, k.gen
	k.mu.Unlock()
	return l, g
}

func (k *Kit) poll() {
	defer func() {
		k.mu.Lock()
		k.loading = false
		k.mu.Unlock()
	}()
	st := readStatus(k.dir)
	k.mu.Lock()
	k.status = st
	k.mu.Unlock()
	info, err := os.Stat(filepath.Join(k.dir, "palette.json"))
	if err != nil {
		return
	}
	k.mu.Lock()
	same := info.ModTime().Equal(k.stamp)
	k.mu.Unlock()
	if !same {
		k.reload()
	}
}

// Face is the kit's font at px pixels, or nil for the bitmap fallback.
func (k *Kit) Face(px int) font.Face {
	k.mu.Lock()
	defer k.mu.Unlock()
	if f, ok := k.faces[px]; ok {
		return f
	}
	var face font.Face
	if k.look.font != nil {
		face, _ = opentype.NewFace(k.look.font, &opentype.FaceOptions{Size: float64(px), DPI: 72, Hinting: font.HintingFull})
	}
	k.faces[px] = face
	return face
}

// Status is the phone's status bar as last read.
func (k *Kit) Status() Status {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.status
}
