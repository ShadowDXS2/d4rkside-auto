package wpp

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"time"
)

// pingEvery is how often the phone pings once a head unit has asked for the
// version. Head units built on Google's receiver library start a 10 s
// watchdog with their version request, restart it on each phone ping, close
// the link when it runs out, and never ping themselves; Android Auto pings
// once a second after the exchange. Tests stretch it.
var pingEvery = time.Second

// Some head units answer the version exchange and then wait for the phone to
// ask them to start. If no start request has come askAfter after the
// exchange, the phone sends an empty one; the head unit answers with a start
// response carrying its endpoint. While it says Wi-Fi is not started yet (or
// projection already started), the phone asks again every askEvery, for up
// to askFor. Head units that start on their own cancel it by doing so.
var (
	askAfter = 5 * time.Second
	askEvery = 2 * time.Second
	askFor   = 50 * time.Second
)

type Setup struct {
	SSID, Pass, BSSID string
	Security          int
	IP                string
	Port              int
}

// Phone is what the phone says about itself in the version response.
// InstanceID is the receiver's "mobile device ID": without it those head units
// ignore every phone message except pings and version responses. It is a
// random identifier kept by this install (LoadInstanceID), never a hardware
// serial.
type Phone struct {
	InstanceID string
}

// Session is the phone's side of the bootstrap once the head unit has sent its
// Wi-Fi details. Join puts the phone on the head unit's network. The phone
// then tells the head unit so with a WifiStartResponse (status 0), and only
// after that runs Connect, which opens the Android Auto connection; the
// WifiConnectionStatus follows Connect. That is a real phone's order: head
// units built on Google's receiver library wait for the start response
// before they speak on the Android Auto connection. Connect may be nil.
type Session struct {
	Join    func(Setup) error
	Connect func(Setup) error
}

func Drive(ctx context.Context, rw io.ReadWriter, join func(Setup) error) error {
	return DriveAs(ctx, rw, Phone{}, join)
}

func DriveAs(ctx context.Context, rw io.ReadWriter, phone Phone, join func(Setup) error) error {
	return DriveSession(ctx, rw, phone, Session{Join: join})
}

func DriveSession(ctx context.Context, rw io.ReadWriter, phone Phone, sess Session) error {
	frames := make(chan frame, 8)
	readErr := make(chan error, 1)
	go func() {
		for {
			f, err := readFrame(rw)
			if err != nil {
				readErr <- err
				return
			}
			frames <- f
		}
	}()

	var setup Setup
	var haveStart bool
	joinErr := make(chan error, 1)
	connErr := make(chan error, 1)
	var joined bool
	var ping <-chan time.Time
	var ask *time.Timer
	var askC <-chan time.Time
	var askUntil time.Time
	stopAsk := func() {
		if ask != nil {
			ask.Stop()
		}
		askC = nil
	}
	defer stopAsk()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-askC:
			if haveStart || time.Now().After(askUntil) {
				stopAsk()
				continue
			}
			if err := writeFrame(rw, idStart, nil); err != nil {
				return err
			}
			ask.Reset(askEvery)
		case <-ping:
			if err := writeFrame(rw, idPing, pingBody(time.Now())); err != nil {
				return err
			}
		case err := <-readErr:
			return err
		case err := <-joinErr:
			joinErr = nil
			if err != nil {
				_ = writeFrame(rw, idConnect, statusBody(statusNoNetwork))
				return err
			}
			if err := writeFrame(rw, idStartR, startResponseBody(statusOK)); err != nil {
				return err
			}
			if sess.Connect == nil {
				connErr <- nil
				continue
			}
			s := setup
			go func() { connErr <- sess.Connect(s) }()
		case err := <-connErr:
			connErr = nil
			if err != nil {
				_ = writeFrame(rw, idConnect, statusBody(statusNoNetwork))
				return err
			}
			if err := writeFrame(rw, idConnect, statusBody(statusOK)); err != nil {
				return err
			}
		case f := <-frames:
			switch f.id {
			case idPing:
				if err := writeFrame(rw, idPong, f.body); err != nil {
					return err
				}
			case idVersion:
				if err := writeFrame(rw, idVersionR, versionBody(f.body, phone)); err != nil {
					return err
				}
				if ping == nil {
					t := time.NewTicker(pingEvery)
					defer t.Stop()
					ping = t.C
				}
				if ask == nil && !haveStart {
					ask = time.NewTimer(askAfter)
					askC = ask.C
					askUntil = time.Now().Add(askAfter + askFor)
				}
			case idStart:
				ip, port, err := parseStart(f.body)
				if err != nil {
					return err
				}
				setup.IP, setup.Port = ip, port
				haveStart = true
				stopAsk()
				if err := writeFrame(rw, idInfoReq, nil); err != nil {
					return err
				}
			case idStartR:
				if haveStart {
					continue
				}
				ip, port, code, err := parseStartResponse(f.body)
				if err != nil {
					return err
				}
				switch {
				case code == statusOK && ip != "" && port != 0:
					setup.IP, setup.Port = ip, port
					haveStart = true
					stopAsk()
					if err := writeFrame(rw, idInfoReq, nil); err != nil {
						return err
					}
				case code == statusNotStarted || code == statusAlreadyStarted:
				default:
					return fmt.Errorf("wpp: head unit refused to start: status %d", code)
				}
			case idInfo:
				if !haveStart {
					return fmt.Errorf("wpp: info before start")
				}
				ssid, pass, bssid, sec, err := parseInfo(f.body)
				if err != nil {
					return err
				}
				setup.SSID, setup.Pass, setup.BSSID, setup.Security = ssid, pass, bssid, sec
				if sec != securityWPA2 {
					_ = writeFrame(rw, idConnect, statusBody(statusCredentials))
					return fmt.Errorf("wpp: security mode %d", sec)
				}
				if joined {
					continue
				}
				joined = true
				s := setup
				go func() { joinErr <- sess.Join(s) }()
			case idReject:
				return fmt.Errorf("wpp: connection rejected")
			}
		}
	}
}

type frame struct {
	id   uint16
	body []byte
}

func readFrame(r io.Reader) (frame, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return frame{}, err
	}
	n := int(binary.BigEndian.Uint16(hdr[:2]))
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return frame{}, err
	}
	return frame{id: binary.BigEndian.Uint16(hdr[2:]), body: body}, nil
}

func writeFrame(w io.Writer, id uint16, body []byte) error {
	buf := make([]byte, 4+len(body))
	binary.BigEndian.PutUint16(buf[:2], uint16(len(body)))
	binary.BigEndian.PutUint16(buf[2:], id)
	copy(buf[4:], body)
	_, err := w.Write(buf)
	return err
}
