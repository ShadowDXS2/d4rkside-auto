// d4wppcheck: does the car answer on its wireless Android Auto service, and
// what does it offer? Read-only from the phone's side: it runs the Bluetooth
// handshake up to the car's Wi-Fi details, reports their SHAPE, and declines
// to join. Never prints the network's name, password, access point or address.
// With -join it goes one step further: it joins the car's Wi-Fi, opens the
// car's Android Auto port once, closes it and leaves the network again.
//
//	d4wppcheck [-join] CAR_BLUETOOTH_ADDRESS
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cargadgetd/cargadgetd/internal/wifi"
	"github.com/cargadgetd/cargadgetd/internal/wpp"
)

var errLooked = errors.New("looked, not joining")
var errJoinTested = errors.New("joined, reached the car, left")

var errSpoke = errors.New("the car spoke")

var tried, spoke atomic.Bool

func main() {
	join := flag.Bool("join", false, "join the car's Wi-Fi, reach its Android Auto port once, then leave")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: d4wppcheck [-join] CAR_BLUETOOTH_ADDRESS")
		os.Exit(2)
	}
	car := flag.Arg(0)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	fmt.Println("bluetooth: looking for the car's wireless Android Auto service")
	rw, err := wpp.Dial(ctx, car)
	if err != nil {
		fmt.Println("bluetooth: no:", err)
		os.Exit(1)
	}
	defer rw.Close()
	fmt.Println("bluetooth: connected to the car's wireless Android Auto service")
	t := &tap{rw: rw, start: time.Now()}
	id, err := wpp.LoadInstanceID()
	if err != nil {
		fmt.Println("instance id: not available:", err)
	} else {
		fmt.Println("instance id: sent in the version reply (random, kept by this install)")
	}

	err = wpp.DriveSession(ctx, t, wpp.Phone{InstanceID: id}, wpp.Session{Join: func(s wpp.Setup) error {
		sec := map[int]string{8: "WPA2 personal"}[s.Security]
		if sec == "" {
			sec = fmt.Sprintf("mode %d", s.Security)
		}
		fmt.Println("car sent: where to connect: address given:", s.IP != "", " port:", s.Port)
		fmt.Println("car sent: wifi network name given:", strings.TrimSpace(s.SSID) != "",
			" password given:", s.Pass != "", " access point given:", s.BSSID != "", " security:", sec)
		if !*join {
			return errLooked
		}
		start := time.Now()
		fmt.Println("wifi: joining the car's network")
		if err := wifi.JoinAP(ctx, s.SSID, s.Pass, s.BSSID); err != nil {
			fmt.Println("wifi: not joined:", err)
			return err
		}
		fmt.Printf("wifi: joined in %.1fs\n", time.Since(start).Seconds())
		return nil
	}, Connect: func(s wpp.Setup) error {
		if !*join {
			return errLooked
		}
		d := net.Dialer{Timeout: 10 * time.Second}
		c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(s.IP, strconv.Itoa(s.Port)))
		if err != nil {
			fmt.Println("tcp: could not reach the car's Android Auto port:", err)
			wifi.Leave()
			fmt.Println("wifi: left the car's network")
			return err
		}
		fmt.Println("tcp: reached the car's Android Auto port; the connection status goes now, then the car should speak first")
		// As a real phone: the connection status follows the connect at
		// once, and the car's first Android Auto message comes after it.
		go func() {
			defer cancel()
			defer func() {
				wifi.Leave()
				fmt.Println("wifi: left the car's network")
			}()
			defer c.Close()
			_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
			var hdr [6]byte
			n, err := io.ReadFull(c, hdr[:])
			if err != nil {
				fmt.Printf("tcp: the car sent %d bytes in 15s: %v\n", n, err)
				return
			}
			spoke.Store(true)
			fmt.Printf("tcp: the car spoke first: channel %d, flags %#x, length %d, message %d\n",
				hdr[0], hdr[1], binary.BigEndian.Uint16(hdr[2:4]), binary.BigEndian.Uint16(hdr[4:6]))
		}()
		tried.Store(true)
		return nil
	}})
	fmt.Printf("frames: the car sent %d bytes in %d frames, the phone sent %d frames (%d pings)\n", t.got, t.carFrames, t.phoneFrames, t.pings)
	if tried.Load() {
		time.Sleep(time.Second)
		if spoke.Load() {
			err = errSpoke
		} else {
			err = errJoinTested
		}
	}
	switch {
	case errors.Is(err, errSpoke):
		fmt.Println("result: the car started Android Auto over Wi-Fi")
	case errors.Is(err, errJoinTested):
		fmt.Println("result: the phone joined the car's Wi-Fi and reached its Android Auto port, but the car did not start Android Auto")
	case errors.Is(err, errLooked):
		fmt.Println("result: the car offers wireless Android Auto and this phone can read its offer")
	case err != nil && strings.Contains(err.Error(), "security mode"):
		fmt.Println("result: the car offers a Wi-Fi security mode we do not handle yet:", err)
	default:
		fmt.Println("result: handshake stopped before the Wi-Fi details:", err)
	}
}

// tap logs each frame's message id and length in both directions. Bodies
// carry the network name, password and addresses, so they are never printed.
type tap struct {
	rw          io.ReadWriter
	start       time.Time
	mu          sync.Mutex
	pending     []byte
	got         int
	carFrames   int
	phoneFrames int
	pings       int
}

var names = map[uint16]string{
	1: "start (where to connect)", 2: "info request", 3: "info (wifi details)",
	4: "version request", 5: "version reply", 6: "connect status",
	7: "start response", 8: "ping", 9: "pong", 10: "reject",
}

func frameName(id uint16) string {
	if n, ok := names[id]; ok {
		return n
	}
	return "unknown"
}

func (t *tap) stamp() string { return fmt.Sprintf("%5.1fs", time.Since(t.start).Seconds()) }

func (t *tap) Read(p []byte) (int, error) {
	n, err := t.rw.Read(p)
	t.mu.Lock()
	defer t.mu.Unlock()
	if n > 0 {
		t.got += n
		t.pending = append(t.pending, p[:n]...)
		for len(t.pending) >= 4 {
			l := int(binary.BigEndian.Uint16(t.pending[:2]))
			id := binary.BigEndian.Uint16(t.pending[2:4])
			if len(t.pending) < 4+l {
				break
			}
			t.carFrames++
			fmt.Printf("%s car   -> id %d %s, %d bytes\n", t.stamp(), id, frameName(id), l)
			if id != 1 && id != 3 {
				shape(t.pending[4:4+l], "        ")
			}
			t.pending = t.pending[4+l:]
		}
	}
	if err != nil {
		fmt.Printf("%s read ended: %v (%d bytes left unframed)\n", t.stamp(), err, len(t.pending))
	}
	return n, err
}

func (t *tap) Write(p []byte) (int, error) {
	if len(p) >= 4 {
		t.mu.Lock()
		t.phoneFrames++
		id := binary.BigEndian.Uint16(p[2:4])
		if id == 8 {
			t.pings++
		}
		if id != 8 || t.pings <= 2 {
			fmt.Printf("%s phone -> id %d %s, %d bytes\n", t.stamp(), id, frameName(id), len(p)-4)
			if id != 8 {
				shape(p[4:], "        ")
			}
		}
		t.mu.Unlock()
	}
	return t.rw.Write(p)
}

// shape prints a protobuf body's layout: field numbers, wire types, numbers
// below 100000, and the length of anything else. Text is never printed.
func shape(b []byte, pad string) {
	if !walk(b, pad, true) {
		fmt.Printf("%snot protobuf, %d bytes\n", pad, len(b))
	}
}

func walk(b []byte, pad string, print bool) bool {
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 || key>>3 == 0 {
			return false
		}
		b = b[n:]
		num := key >> 3
		switch key & 7 {
		case 0:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return false
			}
			b = b[n:]
			if print {
				if v >= 1<<63 {
					fmt.Printf("%sfield %d number %d\n", pad, num, int64(v))
				} else if v < 100000 {
					fmt.Printf("%sfield %d number %d\n", pad, num, v)
				} else {
					fmt.Printf("%sfield %d large number\n", pad, num)
				}
			}
		case 1:
			if len(b) < 8 {
				return false
			}
			b = b[8:]
			if print {
				fmt.Printf("%sfield %d fixed64\n", pad, num)
			}
		case 2:
			ln, n := binary.Uvarint(b)
			if n <= 0 || uint64(len(b[n:])) < ln {
				return false
			}
			sub := b[n : n+int(ln)]
			b = b[n+int(ln):]
			if !print {
				continue
			}
			if len(sub) > 0 && !printable(sub) && walk(sub, pad, false) {
				fmt.Printf("%sfield %d message, %d bytes:\n", pad, num, len(sub))
				walk(sub, pad+"    ", true)
			} else if printable(sub) {
				fmt.Printf("%sfield %d text, %d characters\n", pad, num, len(sub))
			} else {
				fmt.Printf("%sfield %d bytes, %d long\n", pad, num, len(sub))
			}
		case 5:
			if len(b) < 4 {
				return false
			}
			b = b[4:]
			if print {
				fmt.Printf("%sfield %d fixed32\n", pad, num)
			}
		default:
			return false
		}
	}
	return true
}

func printable(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}
