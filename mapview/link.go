package main

// The line to the map engine (apps/auto/mapcore, d4rkside-mapcore serve): one
// socket only this user can reach, and the frames it draws in memory both
// sides map. The engine runs in a program of its own so that nothing it does
// can take the car screen down with it.
//
// What is said over the line is in mapcore's service.hpp. Nothing said is
// kept anywhere but here and there in memory, and none of it is logged.

import (
	"bufio"
	"errors"
	"fmt"
	"image"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	frameHeader = 64
	frameMagic  = "D4MF"
)

// frames is the engine's memory, mapped: a header and two pictures, of which
// the header says which is whole.
type frames struct {
	mem  []byte
	w, h int
}

// runtimeDir is where the socket and the frames are; "" when there is none.
func runtimeDir() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Join(dir, "d4rkside")
}

// openFrames maps the file the engine named. Only a file of the engine's own
// naming in our own folder: what comes down the socket is not trusted to
// point anywhere else.
func openFrames(dir, path string, w, h int) (*frames, error) {
	clean := filepath.Clean(path)
	if dir == "" || filepath.Dir(clean) != filepath.Clean(dir) || !strings.HasPrefix(filepath.Base(clean), "mapcore.frame.") {
		return nil, errors.New("not the engine's frame file")
	}
	if w < 320 || h < 240 || w > 4096 || h > 4096 {
		return nil, errors.New("not a size a screen has")
	}
	fd, err := syscall.Open(clean, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	size := frameHeader + w*h*4*2
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil || st.Size < int64(size) {
		return nil, errors.New("the frame file is shorter than its size says")
	}
	mem, err := syscall.Mmap(fd, 0, size, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	f := &frames{mem: mem, w: w, h: h}
	if string(mem[:4]) != frameMagic || f.u32(4) != 1 || int(f.u32(8)) != w || int(f.u32(12)) != h {
		f.close()
		return nil, errors.New("not a frame file of this version and size")
	}
	return f, nil
}

func (f *frames) u32(at int) uint32 {
	return atomic.LoadUint32((*uint32)(unsafe.Pointer(&f.mem[at])))
}

// count is how many frames the engine has finished.
func (f *frames) count() uint64 {
	return atomic.LoadUint64((*uint64)(unsafe.Pointer(&f.mem[24])))
}

// copyTo puts the whole frame on dst, which must be its size. False when no
// frame has been drawn yet.
func (f *frames) copyTo(dst *image.RGBA) bool {
	b := dst.Bounds()
	if b.Dx() != f.w || b.Dy() != f.h {
		return false
	}
	row := f.w * 4
	for try := 0; try < 3; try++ {
		before := f.count()
		if before == 0 {
			return false
		}
		front := int(f.u32(16) & 1)
		src := f.mem[frameHeader+front*row*f.h:]
		for y := 0; y < f.h; y++ {
			copy(dst.Pix[dst.PixOffset(b.Min.X, b.Min.Y+y):][:row], src[y*row:][:row])
		}
		// The engine writes the other picture next, and this one only the
		// time after: two frames on while this copied means it may be torn.
		if f.count()-before < 2 {
			break
		}
	}
	return true
}

func (f *frames) close() {
	if f != nil && f.mem != nil {
		_ = syscall.Munmap(f.mem)
		f.mem = nil
	}
}

// result is one place a search found.
type result struct {
	name, address string
	metres        int // from the car; below zero with no fix
}

// trip is what the engine says of the route: state is idle, routing,
// preview, navigating, arrived or error.
type trip struct {
	state           string
	name, why       string
	metres, seconds int
}

// guide is the next thing to do on the route. turn is CoMaps' CarDirection.
type guide struct {
	turn, exit      int
	toTurn          int // metres
	metres, seconds int // left to go
	street          string
}

// Modes, as the engine counts them.
const (
	modeWaiting   = 0
	modeNone      = 1
	modeNotFollow = 2
	modeFollow    = 3
	modeRotate    = 4
)

// link keeps the line up: it calls again when the engine is not there, and
// on every new call says again everything the engine needs to know.
type link struct {
	dir string

	mu      sync.Mutex
	conn    net.Conn
	frames  *frames
	mode    int
	upSince time.Time // when the line last came up; zero while down
	downAt  time.Time // when it was first found down

	// What the engine must be told again on a new call.
	w, h   int
	scale  float64
	look   string
	fix    string // the last fix line; here and in the engine's memory only
	active bool
	// What the engine has said of searches and of the route.
	coming    []result // the r lines of a list not yet closed by its results line
	results   []result
	resultsID int
	searched  bool // the list is the whole answer, not a first part of it
	trip      trip
	guide     guide
	haveGuide bool
	limit     float64 // the road's limit in km/h; below zero unknown, zero none

	// The engine is started by the first call and leaves when nobody has
	// called for a while, so the line is only held while the app is wanted
	// on the screen: a phone away from the car runs no map engine.
	wanted bool

	stop chan struct{}
}

func newLink(dir string) *link {
	l := &link{dir: dir, mode: modeWaiting, stop: make(chan struct{}), downAt: time.Now(), limit: -1, trip: trip{state: "idle"}}
	go l.run()
	return l
}

func (l *link) close() {
	select {
	case <-l.stop:
	default:
		close(l.stop)
	}
	l.mu.Lock()
	if l.conn != nil {
		l.conn.Close()
	}
	l.mu.Unlock()
}

func (l *link) run() {
	for {
		select {
		case <-l.stop:
			return
		default:
		}
		if l.dir == "" {
			return // nowhere private to look: the app says so on the screen
		}
		l.mu.Lock()
		wanted := l.wanted
		l.mu.Unlock()
		if !wanted {
			select {
			case <-l.stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		conn, err := net.DialTimeout("unix", filepath.Join(l.dir, "mapcore.sock"), time.Second)
		if err != nil {
			select {
			case <-l.stop:
				return
			case <-time.After(time.Second):
			}
			continue
		}
		l.mu.Lock()
		l.conn, l.upSince, l.mode = conn, time.Now(), modeWaiting
		l.sayLocked("hello 1")
		if l.w > 0 {
			l.sayLocked(fmt.Sprintf("size %d %d %.2f", l.w, l.h, l.scale))
		}
		if l.look != "" {
			l.sayLocked("look " + l.look)
		}
		if l.fix != "" {
			l.sayLocked(l.fix)
		}
		if !l.active {
			l.sayLocked("active 0")
		}
		l.mu.Unlock()

		lines := bufio.NewScanner(conn)
		for lines.Scan() {
			l.heard(lines.Text())
		}
		conn.Close()
		l.mu.Lock()
		if l.conn == conn {
			l.conn = nil
		}
		l.frames.close()
		l.frames, l.upSince, l.downAt = nil, time.Time{}, time.Now()
		// An engine that has gone has no route and knows no road.
		l.trip, l.haveGuide, l.limit, l.coming = trip{state: "idle"}, false, -1, nil
		l.mu.Unlock()
	}
}

// heard is one line from the engine. A name, where there is one, follows a tab.
func (l *link) heard(line string) {
	head, rest, _ := strings.Cut(line, "\t")
	w := strings.Fields(head)
	if len(w) == 0 {
		return
	}
	num := func(i int) int {
		if i >= len(w) {
			return 0
		}
		n, _ := strconv.Atoi(w[i])
		return n
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case w[0] == "r" && len(w) == 2:
		f := strings.Split(rest, "\t")
		if len(f) == 3 && len(l.coming) < 16 {
			m, _ := strconv.Atoi(f[2])
			l.coming = append(l.coming, result{name: f[0], address: f[1], metres: m})
		}
	case w[0] == "results" && len(w) == 4:
		l.results, l.resultsID, l.searched, l.coming = l.coming, num(1), num(3) == 1, nil
	case w[0] == "trip" && len(w) >= 2:
		t := trip{state: w[1]}
		switch w[1] {
		case "idle":
		case "routing", "navigating", "arrived":
			t.name = rest
		case "preview":
			t.name, t.metres, t.seconds = rest, num(2), num(3)
		case "error":
			t.why = rest
		default:
			return
		}
		if t.state != "navigating" {
			l.haveGuide = false
		}
		l.trip = t
	case w[0] == "nav" && len(w) == 6:
		l.guide = guide{turn: num(1), exit: num(2), toTurn: num(3), metres: num(4), seconds: num(5), street: rest}
		l.haveGuide = true
	case w[0] == "limit" && len(w) == 2:
		if v, err := strconv.ParseFloat(w[1], 64); err == nil {
			l.limit = v
		}
	case w[0] == "mode" && len(w) == 2:
		if m, err := strconv.Atoi(w[1]); err == nil && m >= modeWaiting && m <= modeRotate {
			l.mode = m
		}
	case w[0] == "frames" && len(w) == 4:
		fw, e1 := strconv.Atoi(w[2])
		fh, e2 := strconv.Atoi(w[3])
		if e1 != nil || e2 != nil {
			return
		}
		if f, err := openFrames(l.dir, w[1], fw, fh); err == nil {
			l.frames.close()
			l.frames = f
		}
	}
}

func (l *link) sayLocked(line string) {
	if l.conn == nil {
		return
	}
	l.conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := l.conn.Write([]byte(line + "\n")); err != nil {
		l.conn.Close() // the reader sees it and calls again
	}
}

func (l *link) say(line string) {
	l.mu.Lock()
	l.sayLocked(line)
	l.mu.Unlock()
}

func (l *link) setSize(w, h int, scale float64) {
	l.mu.Lock()
	if w != l.w || h != l.h || scale != l.scale {
		l.w, l.h, l.scale = w, h, scale
		l.sayLocked(fmt.Sprintf("size %d %d %.2f", w, h, scale))
	}
	l.mu.Unlock()
}

func (l *link) setLook(look string) {
	l.mu.Lock()
	if look != l.look {
		l.look = look
		l.sayLocked("look " + look)
	}
	l.mu.Unlock()
}

// release hangs up: the app has been off the screen long enough that the
// engine may go. The next draw calls it back.
func (l *link) release() {
	l.mu.Lock()
	l.wanted, l.active = false, false
	if l.conn != nil {
		l.conn.Close()
	}
	l.mu.Unlock()
}

func (l *link) setActive(on bool) {
	l.mu.Lock()
	if on && !l.wanted {
		l.wanted, l.downAt = true, time.Now()
	}
	if on != l.active {
		l.active = on
		if on {
			l.sayLocked("active 1")
		} else {
			l.sayLocked("active 0")
		}
	}
	l.mu.Unlock()
}

// setFix passes the car's position on. kmh and course are below zero when
// the receiver has none.
func (l *link) setFix(lat, lon, acc float64, kmh int, course float64) {
	line := fmt.Sprintf("fix %.6f %.6f %.1f %d %.1f", lat, lon, acc, kmh, course)
	l.mu.Lock()
	l.fix = line
	l.sayLocked(line)
	l.mu.Unlock()
}

// state is what the screen needs to know of the line.
func (l *link) state(now time.Time) (up bool, downFor time.Duration, mode int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn != nil {
		return true, 0, l.mode
	}
	return false, now.Sub(l.downAt), l.mode
}

// search asks for places. The answer comes as results with this id.
func (l *link) search(id int, text string) {
	l.mu.Lock()
	l.coming = nil
	l.sayLocked("search " + strconv.Itoa(id) + " " + strings.Join(strings.Fields(text), " "))
	l.mu.Unlock()
}

// found is the last list the engine sent, and which search it answers.
func (l *link) found() (list []result, id int, whole bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.results, l.resultsID, l.searched
}

// route is the trip, the next thing to do on it, and the road's limit.
func (l *link) route() (trip, guide, bool, float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.trip, l.guide, l.haveGuide, l.limit
}

// paint puts the engine's latest frame on dst. False when there is none of
// dst's size.
func (l *link) paint(dst *image.RGBA) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.frames != nil && l.frames.copyTo(dst)
}
