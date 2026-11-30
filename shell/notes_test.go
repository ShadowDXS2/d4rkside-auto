package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fedShell(t *testing.T) *Shell {
	t.Helper()
	dir := t.TempDir()
	writeKit(t, dir, "#ff2020", "dark", true)
	return newShell(t, dir)
}

func TestANoteIsShownAndWithdrawn(t *testing.T) {
	s := fedShell(t)
	now := time.Now()
	s.feed([]byte(`{"id":7,"kind":"message","title":"Ada","body":"See you at six","sticky":false}`), now)
	if s.note == nil || s.note.title != "Ada" || s.note.kind != "message" || !now.Add(noteHold).Equal(s.note.until) {
		t.Fatalf("note %+v", s.note)
	}
	s.feed([]byte(`{"close":8}`), now)
	if s.note == nil {
		t.Fatal("another id's withdrawal took the banner down")
	}
	s.feed([]byte(`{"close":7}`), now)
	if s.note != nil {
		t.Fatal("still up after its withdrawal")
	}
}

func TestThePhoneRingingStaysAndIsNotCovered(t *testing.T) {
	s := fedShell(t)
	now := time.Now()
	s.feed([]byte(`{"id":3,"kind":"call","title":"Incoming call","body":"Ada · Mobile","sticky":true}`), now)
	s.feed([]byte(`{"id":4,"kind":"message","title":"Bo","body":"hi","sticky":false}`), now.Add(time.Second))
	if s.note == nil || s.note.id != 3 {
		t.Fatalf("a text covered the ringing banner: %+v", s.note)
	}
	if !s.note.until.After(now.Add(noteHold)) {
		t.Fatal("ringing banner leaves as soon as a text would")
	}
	// The same call, said again with more known about the caller.
	s.feed([]byte(`{"id":3,"kind":"call","title":"Incoming call","body":"Ada · Mobile · Erie","sticky":true}`), now.Add(2*time.Second))
	if !strings.HasSuffix(s.note.body, "Erie") {
		t.Fatal("the call's own update was dropped")
	}
	s.feed([]byte(`{"close":3}`), now.Add(3*time.Second))
	if s.note != nil {
		t.Fatal("still ringing on the car after the phone stopped")
	}
}

func TestNonsenseIsIgnored(t *testing.T) {
	s := fedShell(t)
	now := time.Now()
	for _, line := range []string{``, `not json`, `{"id":1}`, `{"id":1,"kind":"message","title":"","body":""}`, `[1,2]`} {
		s.feed([]byte(line), now)
		if s.note != nil {
			t.Fatalf("%q put up a banner", line)
		}
	}
	if notePicture(2, 2, "00") != nil || notePicture(0, 1, "") != nil || notePicture(1, 1, "zzzzzzzz") != nil {
		t.Fatal("a bad picture was accepted")
	}
	if p := notePicture(1, 1, "ff000080"); p == nil || p.Pix[3] != 0x80 {
		t.Fatal("a good picture was refused")
	}
}

func TestATouchOnTheBannerHidesItAndGoesNoFurther(t *testing.T) {
	s := fedShell(t)
	now := time.Now()
	s.feed([]byte(`{"id":7,"kind":"calendar","title":"Dentist","body":"in 30 minutes","sticky":false}`), now)
	r := bannerRect(1280, 720, false)
	x, y := r.Min.X+r.Dx()/2, r.Min.Y+r.Dy()/2
	if !s.tapBanner(x, y, 1, now) || s.note != nil {
		t.Fatal("a touch on the banner did not hide it")
	}
	if !s.tapBanner(x, y, 0, now) {
		t.Fatal("the lift of that touch went on to what is underneath")
	}
	if s.tapBanner(x, y, 1, now) {
		t.Fatal("a touch where a banner was is still taken")
	}
}

func TestTheShellsLinesAreReadFromItsSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "car-notes")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := fedShell(t)
	go s.watchNotes(path)
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(c, "{\"id\":9,\"kind\":\"call\",\"title\":\"Incoming call\",\"body\":\"Ada\",\"sticky\":true,\"icon\":{\"w\":96,\"h\":96,\"rgba\":\"%s\"}}\n", strings.Repeat("ff", 96*96*4))
	up := func(want bool) bool {
		for i := 0; i < 200; i++ {
			s.mu.Lock()
			got := s.note != nil
			s.mu.Unlock()
			if got == want {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	if !up(true) {
		t.Fatal("the line never became a banner")
	}
	s.mu.Lock()
	icon := s.note.icon
	s.mu.Unlock()
	if icon == nil || icon.Rect.Dx() != 96 {
		t.Fatal("the picture did not come through")
	}
	// The shell goes away mid-ring: the banner must not ring on for ever.
	c.Close()
	if !up(false) {
		t.Fatal("a ringing banner outlived the shell that was to withdraw it")
	}
}

func TestBannerPreviews(t *testing.T) {
	if os.Getenv("PREVIEW") == "" {
		t.Skip("PREVIEW not set")
	}
	now := time.Now()
	for name, line := range map[string]string{
		"note-call":     `{"id":3,"kind":"call","title":"Incoming call","body":"Ada Lovelace · Mobile · Erie, PA","sticky":true}`,
		"note-message":  `{"id":4,"kind":"message","title":"Ada Lovelace","body":"Running ten minutes late, order me the usual and I will see you there","sticky":false}`,
		"note-calendar": `{"id":5,"kind":"calendar","title":"Dentist","body":"in 30 minutes","sticky":false}`,
		"note-chat":     `{"id":6,"kind":"chat","title":"Bo","body":"","sticky":false}`,
	} {
		s := fedShell(t)
		s.feed([]byte(line), now)
		save(t, frame(s, now), name)
	}
}
