package gps

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Textbook sentences (NMEA 0183 examples), not a recording.
const sample = "$GPGSV,2,1,08,01,40,083,46,02,17,308,41,12,07,344,39,14,22,228,45*75\r\n" +
	"$GPGSA,A,3,01,02,12,14,,,,,,,,,1.5,0.9,1.2*3C\r\n" +
	"$GPGGA,123519,4807.038,N,01131.000,E,1,08,0.9,545.4,M,46.9,M,,*47\r\n" +
	"$GPRMC,123519,A,4807.038,N,01131.000,E,022.4,084.4,230394,003.1,W*6A\r\n"

func TestNMEAFix(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "nmea.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		c.Write([]byte(sample))
		time.Sleep(time.Second)
		c.Close()
	}()
	os.Setenv("D4RKSIDE_NMEA", sock)
	defer os.Unsetenv("D4RKSIDE_NMEA")
	src := Open("nmea")
	defer src.Close()
	deadline := time.Now().Add(2 * time.Second)
	var f Fix
	for time.Now().Before(deadline) {
		f = src.Snapshot()
		if f.HasPos && f.HasSpeed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !f.HasPos || f.Lat < 48.11 || f.Lat > 48.12 || f.Lon < 11.51 || f.Lon > 11.52 {
		t.Fatalf("position: %+v", f)
	}
	if !f.HasSpeed || f.Kmh != 41 || !f.HasCourse || f.Course != 84.4 {
		t.Fatalf("speed/course: %+v", f)
	}
	if f.AccM != 4.5 {
		t.Fatalf("accuracy %v", f.AccM)
	}
}

func TestBadChecksumIsDropped(t *testing.T) {
	if nmeaFields("$GPGGA,123519,4807.038,N,01131.000,E,1,08,0.9,545.4,M,46.9,M,,*48") != nil {
		t.Fatal("bad checksum accepted")
	}
}

func TestPRNsLandWhereSatMetaLooks(t *testing.T) {
	for _, c := range []struct {
		talker string
		in     int
		net    string
	}{{"GP", 5, "GPS"}, {"GL", 3, "GLONASS"}, {"GL", 70, "GLONASS"}, {"GA", 11, "Galileo"}, {"BD", 20, "BeiDou"}, {"QZ", 2, "QZSS"}} {
		if _, n, _ := satMeta(nmeaPRN(c.talker, c.in)); n != c.net {
			t.Fatalf("%s %d -> %s", c.talker, c.in, n)
		}
	}
}

func nmeaLine(body string) string {
	var sum byte
	for i := 0; i < len(body); i++ {
		sum ^= body[i]
	}
	const hex = "0123456789ABCDEF"
	return "$" + body + "*" + string([]byte{hex[sum>>4], hex[sum&15]})
}

func feed(s *nmeaSource, at time.Time, bodies ...string) {
	for _, b := range bodies {
		s.line(nmeaLine(b), at)
	}
}

func newNMEA() *nmeaSource {
	return &nmeaSource{sats: map[int]nmeaSat{}, used: map[int]bool{}}
}

// The sky is everything about the fix but where it is.
func TestTheSkyIsWhatTheReceiverSees(t *testing.T) {
	s := newNMEA()
	now := time.Now()
	feed(s, now,
		"GPGSV,2,1,08,01,40,083,46,02,17,308,41,12,07,344,39,14,22,228,45",
		"GLGSV,1,1,01,03,55,120,33",
		"GBGSV,1,1,01,423,10,200,23",
		"GPGSA,A,3,01,02,12,14,,,,,,,,,1.5,0.9,1.2",
		"GPRMC,123519,A,4807.038,N,01131.000,E,022.4,084.4,230394,003.1,W",
		"GPGGA,123519,4807.038,N,01131.000,E,1,08,0.9,545.4,M,46.9,M,,",
	)
	sky := s.Snapshot().Sky
	if sky == nil {
		t.Fatal("no sky")
	}
	if sky.Mode != 3 || sky.Quality != "GPS" || sky.Used != 4 || sky.Visible != 6 {
		t.Fatalf("fix: %+v", sky)
	}
	if sky.PDOP != 1.5 || sky.HDOP != 0.9 || sky.VDOP != 1.2 {
		t.Fatalf("dop: %+v", sky)
	}
	if !sky.HasAlt || sky.AltM != 545.4 || !sky.HasGeoid || sky.GeoidM != 46.9 {
		t.Fatalf("height: %+v", sky)
	}
	if sky.UTC != "1994-03-23T12:35:19Z" {
		t.Fatalf("clock %q", sky.UTC)
	}
	byName := map[string]SkySat{}
	for _, b := range sky.Sats {
		byName[b.Name] = b
	}
	if g := byName["G1"]; !g.Used || g.System != "GPS" || g.El != 40 || g.Az != 83 || g.SNR != 46 || g.Flag != "us" {
		t.Fatalf("G1 %+v", g)
	}
	if r := byName["R3"]; r.Used || r.System != "GLONASS" || r.SNR != 33 {
		t.Fatalf("R3 %+v", r)
	}
	// A receiver that numbers BeiDou from 401.
	if c := byName["C23"]; c.System != "BeiDou" || c.SNR != 23 {
		t.Fatalf("C23 %+v, of %+v", c, sky.Sats)
	}
}

func TestASearchingReceiverStillHasASky(t *testing.T) {
	s := newNMEA()
	feed(s, time.Now(),
		"GPGSV,1,1,02,01,40,083,22,02,17,308,",
		"GPGGA,123519,,,,,0,00,,,M,,M,,",
	)
	f := s.Snapshot()
	if f.HasPos || f.Sky == nil || f.Sky.Mode != 0 || f.Sky.Visible != 2 || f.Sky.Used != 0 {
		t.Fatalf("%+v sky %+v", f, f.Sky)
	}
}
