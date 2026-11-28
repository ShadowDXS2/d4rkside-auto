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
