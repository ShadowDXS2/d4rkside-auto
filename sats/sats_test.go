package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// overhead is a sky like the phone's receiver reports: four systems, some
// satellites in the fix, some only heard, one heard but not yet placed.
func overhead() sky {
	v := sky{Mode: 3, Quality: "GPS", PDOP: 1.4, HDOP: 0.8, VDOP: 1.1, HasAlt: true, AltM: 152.4, UTC: "2026-11-30T23:35:07Z"}
	add := func(system, letter string, base, n int, used int) {
		for i := 0; i < n; i++ {
			b := bird{PRN: base + i*3 + 1, Name: fmt.Sprintf("%s%d", letter, i*3+1), System: system,
				El: 8 + (i*23+base)%78, Az: (i*67 + base*5) % 360, SNR: 18 + (i*11+base)%30, Used: i < used}
			v.Sats = append(v.Sats, b)
		}
	}
	add("GPS", "G", 0, 10, 7)
	add("GLONASS", "R", 64, 7, 3)
	add("Galileo", "E", 300, 7, 3)
	add("BeiDou", "C", 200, 4, 1)
	v.Sats = append(v.Sats, bird{PRN: 223, Name: "C23", System: "BeiDou", SNR: 23})
	for _, b := range v.Sats {
		v.Visible++
		if b.Used {
			v.Used++
		}
	}
	return v
}

func show(t *testing.T, s *Sats, v sky, now time.Time) {
	t.Helper()
	doc, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	s.Sky(string(doc), now)
}

func screen(s *Sats, now time.Time) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, 1148, 720))
	s.Draw(dst, now)
	return dst
}

func inked(img *image.RGBA, r image.Rectangle, c [3]uint8) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p := img.RGBAAt(x, y)
			if p.R == c[0] && p.G == c[1] && p.B == c[2] {
				n++
			}
		}
	}
	return n
}

func TestEverySatelliteIsOnTheScreenTwice(t *testing.T) {
	s := newSats(NewKit(t.TempDir()))
	now := time.Now()
	v := overhead()
	show(t, s, v, now)
	img := screen(s, now)
	// One bar each, and a dot for each that has a place in the sky.
	placed := 0
	for _, b := range v.Sats {
		if b.El != 0 || b.Az != 0 {
			placed++
		}
	}
	if len(s.hits) != len(v.Sats)+placed {
		t.Fatalf("%d things to touch, want %d bars and %d dots", len(s.hits), len(v.Sats), placed)
	}
	// Each system is there in its own colour.
	for _, sys := range systems[:4] {
		if n := inked(img, img.Rect, [3]uint8{sys.c.R, sys.c.G, sys.c.B}); n < 200 {
			t.Fatalf("%s has %d pixels of its colour", sys.name, n)
		}
	}
	// Nothing is drawn outside its card: the gaps between them are bare.
	bg := img.RGBAAt(2, 2)
	for x := 0; x < 1148; x++ {
		if img.RGBAAt(x, 10) != bg || img.RGBAAt(x, 709) != bg {
			t.Fatalf("something is drawn in the margin at x=%d", x)
		}
	}
}

func TestTouchingASatellitePicksIt(t *testing.T) {
	s := newSats(NewKit(t.TempDir()))
	now := time.Now()
	show(t, s, overhead(), now)
	screen(s, now)
	// The last thing drawn is a bar: C23's, the one with no place in the sky.
	h := s.hits[len(s.hits)-1]
	at := image.Pt((h.r.Min.X+h.r.Max.X)/2, (h.r.Min.Y+h.r.Max.Y)/2)
	s.Touch(at.X, at.Y, 1)
	s.Touch(at.X, at.Y, 0)
	if s.picked != 223 {
		t.Fatalf("picked %d, want C23 (223)", s.picked)
	}
	// A finger that slid off picks nothing new.
	s.Touch(at.X, at.Y, 1)
	s.Touch(5, 5, 0)
	if s.picked != 223 {
		t.Fatalf("a slide changed the pick to %d", s.picked)
	}
	// The same one again lets it go.
	s.Touch(at.X, at.Y, 1)
	s.Touch(at.X, at.Y, 0)
	if s.picked != 0 {
		t.Fatalf("still picked: %d", s.picked)
	}
}

func TestAnOldSkyIsNotShown(t *testing.T) {
	s := newSats(NewKit(t.TempDir()))
	now := time.Now()
	show(t, s, overhead(), now)
	screen(s, now.Add(time.Minute))
	if len(s.hits) != 0 {
		t.Fatalf("a minute-old sky is still drawn: %d satellites", len(s.hits))
	}
	// And the receiver saying it has gone clears it at once.
	show(t, s, overhead(), now)
	s.Sky("{}", now)
	screen(s, now)
	if len(s.hits) != 0 {
		t.Fatalf("drawn after the receiver went: %d", len(s.hits))
	}
}

// What d4rkside-cargadgetd sends, word for word (its internal/gps Sky).
const fromTheDaemon = `{"mode":3,"quality":"GPS","used":2,"visible":3,"pdop":1.5,"hdop":0.9,"vdop":1.2,"has_alt":true,"alt_m":545.4,"has_geoid":true,"geoid_m":46.9,"utc":"1994-03-23T12:35:19Z","sats":[{"prn":1,"name":"G1","system":"GPS","flag":"us","el":40,"az":83,"snr":46,"used":true},{"prn":2,"name":"G2","system":"GPS","flag":"us","el":17,"az":308,"snr":41,"used":true},{"prn":223,"name":"C23","system":"BeiDou","flag":"cn","el":10,"az":200,"snr":23,"used":false}]}`

func TestTheDaemonsWordsAreUnderstood(t *testing.T) {
	s := newSats(NewKit(t.TempDir()))
	s.Sky(fromTheDaemon, time.Now())
	v := s.sky
	if !s.haveSky || v.Mode != 3 || v.Used != 2 || v.Visible != 3 || v.HDOP != 0.9 || !v.HasAlt || v.AltM != 545.4 || v.UTC == "" {
		t.Fatalf("%+v", v)
	}
	if len(v.Sats) != 3 || v.Sats[0].Name != "G1" || !v.Sats[0].Used || v.Sats[0].SNR != 46 || v.Sats[2].System != "BeiDou" || v.Sats[2].Az != 200 {
		t.Fatalf("%+v", v.Sats)
	}
}

func TestBadJSONChangesNothing(t *testing.T) {
	s := newSats(NewKit(t.TempDir()))
	now := time.Now()
	show(t, s, overhead(), now)
	s.Sky("{not json", now)
	screen(s, now)
	if len(s.hits) == 0 {
		t.Fatal("a broken message cleared the sky")
	}
}

func TestWords(t *testing.T) {
	if got := thousands(1234567); got != "1,234,567" {
		t.Fatal(got)
	}
	if got := thousands(-1200); got != "-1,200" {
		t.Fatal(got)
	}
	if got := thousands(999); got != "999" {
		t.Fatal(got)
	}
	for deg, want := range map[float64]string{0: "N", 44: "NE", 92: "E", 181: "S", 270: "W", 359: "N", -45: "NW"} {
		if got := cardinal(deg); got != want {
			t.Fatalf("%v is %s, want %s", deg, got, want)
		}
	}
	if dopWord(0.8) != "ideal" || dopWord(1.4) != "excellent" || dopWord(7) != "fair" || dopWord(0) != "" {
		t.Fatal("dop words")
	}
}

func TestALockIsSaidInWords(t *testing.T) {
	s := newSats(NewKit(t.TempDir()))
	s.Event(true, "G12", "GPS | United States", time.Now())
	if s.event != "Locked G12 (GPS)" {
		t.Fatal(s.event)
	}
	s.Event(false, "PRN423", "", time.Now())
	if s.event != "Lost PRN423" {
		t.Fatal(s.event)
	}
}

// D4_FRAME=dir writes the screen, with D4_FONT as the phone's font.
func TestDrawTheScreen(t *testing.T) {
	out := os.Getenv("D4_FRAME")
	if out == "" {
		t.Skip("set D4_FRAME to a directory")
	}
	dir := t.TempDir()
	pal := fmt.Sprintf(`{"mode":"dark","dark":true,"accent":"#ff4b3a","radius":18,"font":%q}`, os.Getenv("D4_FONT"))
	os.WriteFile(filepath.Join(dir, "palette.json"), []byte(pal), 0o644)
	now := time.Now()
	for _, name := range []string{"fix", "picked", "none"} {
		s := newSats(NewKit(dir))
		if name != "none" {
			show(t, s, overhead(), now)
			s.Fix(true, 4.0, true, 56, true, 92, now)
			s.Event(true, "E10", "Galileo | European Union", now)
		}
		if name == "picked" {
			s.picked = 7
		}
		img := screen(s, now)
		f, err := os.Create(filepath.Join(out, "sats-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, img)
		f.Close()
	}
}
