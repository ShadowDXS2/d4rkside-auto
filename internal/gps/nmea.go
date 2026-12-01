// D4RKSIDE: gps.backend "nmea" reads the phone's own GNSS (omamobile-gnss)
// with no D-Bus shim in between.
//
// /run/omamobile-gnss/nmea.sock is socket-activated: connecting starts the
// receiver and closing lets it stop, so the receiver runs exactly while the
// car screen holds the GPS, and the Location switch still decides whether it
// can start at all. Speed and course are the receiver's own (RMC), not a
// difference of two positions. Positions are never logged.

package gps

import (
	"bufio"
	"log"
	"math"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const nmeaSock = "/run/omamobile-gnss/nmea.sock"

// nmeaUERE turns HDOP into metres, as the shell's GeoClue settings do.
const nmeaUERE = 5.0

func init() {
	Register("nmea", openNMEA)
}

type nmeaSat struct {
	el, az, snr int
	seen        time.Time
}

type nmeaSource struct {
	mu   sync.Mutex
	fix  Fix
	sats map[int]nmeaSat
	used map[int]bool
	// notes reuses the GeoClue backend's lock/drop bookkeeping.
	notes   geoclueSource
	pending []SatNote
	// What the last sentences said about the fix itself, for Sky.
	mode             int
	pdop, hdop, vdop float64
	utcDate, utcTime string // ddmmyy, hhmmss
	conn             net.Conn
	stop             chan struct{}
	done             chan struct{}
	once             sync.Once
	warned           bool
}

func openNMEA() Source {
	s := &nmeaSource{
		fix:  Fix{Err: "no gps"},
		sats: map[int]nmeaSat{},
		used: map[int]bool{},
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go s.loop()
	return s
}

func nmeaPath() string {
	if p := os.Getenv("D4RKSIDE_NMEA"); p != "" {
		return p
	}
	return nmeaSock
}

func (s *nmeaSource) loop() {
	defer close(s.done)
	for {
		c, err := net.Dial("unix", nmeaPath())
		if err != nil {
			if !s.warned {
				log.Printf("gps: phone GNSS not reachable (is Location on?): %v", err)
				s.warned = true
			}
		} else {
			log.Printf("gps: phone GNSS connected")
			s.warned = false
			s.mu.Lock()
			s.conn = c
			s.mu.Unlock()
			s.read(c)
			c.Close()
			s.set(Fix{Err: "no gps"})
		}
		select {
		case <-s.stop:
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (s *nmeaSource) read(c net.Conn) {
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 4096), 4096)
	for sc.Scan() {
		s.line(sc.Text(), time.Now())
	}
}

// nmeaFields is the sentence without its checksum, split; nil when the
// checksum is wrong.
func nmeaFields(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "$") || len(line) < 7 {
		return nil
	}
	body := line[1:]
	if i := strings.LastIndexByte(body, '*'); i >= 0 {
		want, err := strconv.ParseUint(body[i+1:], 16, 8)
		body = body[:i]
		var got byte
		for j := 0; j < len(body); j++ {
			got ^= body[j]
		}
		if err != nil || byte(want) != got {
			return nil
		}
	}
	return strings.Split(body, ",")
}

// nmeaPRN puts each constellation's satellite numbers where satMeta
// expects them.
func nmeaPRN(talker string, prn int) int {
	switch talker {
	case "GL":
		if prn < 65 {
			return prn + 64
		}
	case "GA":
		if prn < 300 {
			return prn + 300
		}
	case "BD", "GB":
		if prn < 200 {
			return prn + 200
		}
		// Some receivers number BeiDou from 401.
		if prn > 400 && prn <= 463 {
			return prn - 200
		}
	case "QZ", "GQ":
		if prn < 193 {
			return prn + 192
		}
	}
	return prn
}

// gnSystem is NMEA 4.1's GSA system id, as a talker.
func gnSystem(id string) string {
	switch id {
	case "2":
		return "GL"
	case "3":
		return "GA"
	case "4":
		return "BD"
	case "5":
		return "QZ"
	}
	return "GP"
}

func nmeaDeg(v, hemi string) (float64, bool) {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || v == "" {
		return 0, false
	}
	d := math.Floor(f / 100)
	out := d + (f-d*100)/60
	if hemi == "S" || hemi == "W" {
		out = -out
	}
	return out, true
}

func (s *nmeaSource) line(text string, now time.Time) {
	p := nmeaFields(text)
	if len(p) == 0 || len(p[0]) < 5 {
		return
	}
	talker, kind := p[0][:2], p[0][2:]
	s.mu.Lock()
	defer s.mu.Unlock()
	switch kind {
	case "GGA":
		if len(p) < 9 {
			return
		}
		if p[6] == "" || p[6] == "0" {
			s.fix.HasPos = false
			s.fix.HasSpeed = false
			s.fix.HasCourse = false
			s.fix.Err = "no gps"
			// Still searching: the satellites it can hear are worth showing.
			sky := s.epoch(now)
			sky.Mode = 0
			sky.UTC = nmeaUTC(s.utcDate, s.utcTime)
			s.fix.Sky = sky
			return
		}
		lat, ok1 := nmeaDeg(p[2], p[3])
		lon, ok2 := nmeaDeg(p[4], p[5])
		if !ok1 || !ok2 {
			return
		}
		hdop, _ := strconv.ParseFloat(p[8], 64)
		s.fix.HasPos, s.fix.Lat, s.fix.Lon = true, lat, lon
		s.fix.AccM = math.Max(hdop, 0.5) * nmeaUERE
		s.fix.Err = ""
		sky := s.epoch(now)
		sky.Quality = nmeaQuality(p[6])
		if hdop > 0 && sky.HDOP == 0 {
			sky.HDOP = hdop
		}
		if len(p) > 9 {
			if alt, err := strconv.ParseFloat(p[9], 64); err == nil {
				sky.HasAlt, sky.AltM = true, alt
			}
		}
		if len(p) > 11 {
			if sep, err := strconv.ParseFloat(p[11], 64); err == nil {
				sky.HasGeoid, sky.GeoidM = true, sep
			}
		}
		if len(p[1]) >= 6 {
			s.utcTime = p[1][:6]
		}
		sky.UTC = nmeaUTC(s.utcDate, s.utcTime)
		s.fix.Sky = sky
	case "RMC":
		if len(p) > 9 && len(p[9]) == 6 && len(p[1]) >= 6 {
			s.utcDate, s.utcTime = p[9], p[1][:6]
		}
		if len(p) < 9 || p[2] != "A" {
			return
		}
		if kn, err := strconv.ParseFloat(p[7], 64); err == nil {
			s.fix.Kmh = int(math.Round(kn * 1.852))
			s.fix.HasSpeed = true
		}
		if c, err := strconv.ParseFloat(p[8], 64); err == nil && p[8] != "" {
			s.fix.Course, s.fix.HasCourse = c, true
		} else {
			s.fix.HasCourse = false
		}
	case "GSA":
		if len(p) < 15 {
			return
		}
		sys := talker
		if talker == "GN" && len(p) > 18 {
			sys = gnSystem(p[18])
		}
		for _, f := range p[3:15] {
			if n, err := strconv.Atoi(f); err == nil {
				s.used[nmeaPRN(sys, n)] = true
			}
		}
		s.mode, _ = strconv.Atoi(p[2])
		if len(p) > 17 {
			s.pdop, _ = strconv.ParseFloat(p[15], 64)
			s.hdop, _ = strconv.ParseFloat(p[16], 64)
			s.vdop, _ = strconv.ParseFloat(p[17], 64)
		}
	case "GSV":
		for i := 4; i+3 < len(p); i += 4 {
			n, err := strconv.Atoi(p[i])
			if err != nil {
				continue
			}
			num := func(v string) int { x, _ := strconv.Atoi(v); return x }
			s.sats[nmeaPRN(talker, n)] = nmeaSat{el: num(p[i+1]), az: num(p[i+2]), snr: num(p[i+3]), seen: now}
		}
	}
}

// nmeaQuality is GGA's fix quality as a word.
func nmeaQuality(q string) string {
	switch q {
	case "1":
		return "GPS"
	case "2":
		return "DGPS"
	case "3":
		return "PPS"
	case "4":
		return "RTK"
	case "5":
		return "RTK float"
	case "6":
		return "Estimated"
	}
	return ""
}

// nmeaUTC is ddmmyy and hhmmss as RFC 3339, empty until both are known.
func nmeaUTC(date, clock string) string {
	if len(date) != 6 || len(clock) < 6 {
		return ""
	}
	t, err := time.Parse("020106 150405", date+" "+clock[:6])
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// epoch runs once per fix: the satellites of this second become lock/drop
// notes and the Sky it returns, then the used list starts over for the next
// second.
func (s *nmeaSource) epoch(now time.Time) *Sky {
	var f satFix
	for prn, sat := range s.sats {
		if now.Sub(sat.seen) > 5*time.Second {
			delete(s.sats, prn)
			continue
		}
		b := bird{prn: prn, el: sat.el, az: sat.az, snr: sat.snr, used: s.used[prn]}
		if b.used {
			f.used++
		}
		f.birds = append(f.birds, b)
	}
	f.visible = len(f.birds)
	s.pending = append(s.pending, s.notes.notesFor(f, now)...)
	if len(s.pending) > 16 {
		s.pending = s.pending[len(s.pending)-16:]
	}
	s.used = map[int]bool{}
	sky := &Sky{Mode: s.mode, Used: f.used, Visible: f.visible, PDOP: s.pdop, HDOP: s.hdop, VDOP: s.vdop, Sats: []SkySat{}}
	if sky.Mode < 2 && f.used > 0 {
		sky.Mode = 2
	}
	sort.Slice(f.birds, func(i, j int) bool { return f.birds[i].prn < f.birds[j].prn })
	for _, b := range f.birds {
		name, network, country := satMeta(b.prn)
		sky.Sats = append(sky.Sats, SkySat{PRN: b.prn, Name: name, System: network, Flag: flagCode(country), El: b.el, Az: b.az, SNR: b.snr, Used: b.used})
	}
	return sky
}

func (s *nmeaSource) set(f Fix) {
	s.mu.Lock()
	s.fix = f
	s.mu.Unlock()
}

func (s *nmeaSource) Snapshot() Fix {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.fix
	f.Notes, s.pending = s.pending, nil
	return f
}

func (s *nmeaSource) Close() {
	s.once.Do(func() {
		close(s.stop)
		s.mu.Lock()
		if s.conn != nil {
			s.conn.Close()
		}
		s.mu.Unlock()
		<-s.done
	})
}
