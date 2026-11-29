package wpp

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func init() { pingEvery, askAfter = time.Hour, time.Hour }

// The truck's version request: major 1, minor 6, channel type 0, 5180 and
// 5745 MHz. Car info (field 5) is left out here.
var fordVersion = func() []byte {
	b := appendKeyVarint(nil, 1, 1)
	b = appendKeyVarint(b, 2, 6)
	b = appendKeyVarint(b, 3, 0)
	b = appendKeyVarint(b, 4, 5180)
	b = appendKeyVarint(b, 4, 5745)
	return b
}()

func TestVersionResponseCarriesInstanceID(t *testing.T) {
	body := versionBody(fordVersion, Phone{InstanceID: "abc"})
	fields, err := parseProto(body)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int]protoField{}
	for _, f := range fields {
		got[f.num] = f
	}
	if got[1].u != 1 || got[2].u != 6 || !got[4].varint || got[4].u != 0 {
		t.Fatalf("version fields %+v", fields)
	}
	if string(got[3].raw) != "abc" || !got[5].varint || got[5].u != 0 {
		t.Fatalf("serial or channel type %+v", fields)
	}
	info, err := parseProto(got[6].raw)
	if err != nil || len(info) != 1 || info[0].num != 1 || string(info[0].raw) != "abc" {
		t.Fatalf("phone info %x", got[6].raw)
	}
	bare, _ := parseProto(versionBody(fordVersion, Phone{}))
	for _, f := range bare {
		if f.num == 3 || f.num == 6 {
			t.Fatal("serial or phone info sent without an instance id")
		}
	}
}

func TestPingsFollowTheVersionExchange(t *testing.T) {
	old := pingEvery
	pingEvery = 50 * time.Millisecond
	defer func() { pingEvery = old }()

	hu, phone := net.Pipe()
	defer hu.Close()
	defer phone.Close()
	_ = hu.SetDeadline(time.Now().Add(3 * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = DriveAs(ctx, phone, Phone{InstanceID: "abc"}, func(Setup) error { return nil }) }()

	if err := writeFrame(hu, idVersion, fordVersion); err != nil {
		t.Fatal(err)
	}
	if f := mustFrame(t, hu); f.id != idVersionR {
		t.Fatalf("first frame id=%d", f.id)
	}
	for i := 0; i < 2; i++ {
		f := mustFrame(t, hu)
		code, ok := statusCode(f.body)
		if f.id != idPing || !ok || code == 0 {
			t.Fatalf("ping %d: id=%d body=%x", i, f.id, f.body)
		}
	}
}

func TestNoPingsWithoutAVersionRequest(t *testing.T) {
	old := pingEvery
	pingEvery = 20 * time.Millisecond
	defer func() { pingEvery = old }()

	hu, phone := net.Pipe()
	defer hu.Close()
	defer phone.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = Drive(ctx, phone, func(Setup) error { return nil }) }()

	_ = hu.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	if _, err := readFrame(hu); err == nil {
		t.Fatal("phone sent a frame before any version request")
	}
}

func TestInstanceIDIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s", "id")
	a, err := loadInstanceID(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := loadInstanceID(path)
	if err != nil {
		t.Fatal(err)
	}
	if a != b || len(a) != 36 || a[14] != '4' {
		t.Fatalf("ids %q %q", a, b)
	}
}

func TestPhoneAsksAHeadUnitThatWaits(t *testing.T) {
	oldAfter, oldEvery := askAfter, askEvery
	askAfter, askEvery = 30*time.Millisecond, 30*time.Millisecond
	defer func() { askAfter, askEvery = oldAfter, oldEvery }()

	hu, phone := net.Pipe()
	defer hu.Close()
	defer phone.Close()
	_ = hu.SetDeadline(time.Now().Add(3 * time.Second))
	got := make(chan Setup, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = DriveAs(ctx, phone, Phone{InstanceID: "abc"}, func(s Setup) error { got <- s; return nil })
	}()

	if err := writeFrame(hu, idVersion, fordVersion); err != nil {
		t.Fatal(err)
	}
	if f := mustFrame(t, hu); f.id != idVersionR {
		t.Fatalf("first frame id=%d", f.id)
	}
	if f := mustFrame(t, hu); f.id != idStart || len(f.body) != 0 {
		t.Fatalf("ask id=%d body=%x", f.id, f.body)
	}
	code := int64(statusNotStarted)
	notYet := appendKeyVarint(nil, 3, uint64(code))
	if err := writeFrame(hu, idStartR, notYet); err != nil {
		t.Fatal(err)
	}
	if f := mustFrame(t, hu); f.id != idStart {
		t.Fatalf("second ask id=%d", f.id)
	}
	ok := appendKeyBytes(nil, 1, "10.0.0.1")
	ok = appendKeyVarint(ok, 2, 5288)
	ok = appendKeyVarint(ok, 3, 0)
	if err := writeFrame(hu, idStartR, ok); err != nil {
		t.Fatal(err)
	}
	for {
		f := mustFrame(t, hu)
		if f.id == idStart {
			continue
		}
		if f.id != idInfoReq {
			t.Fatalf("after start response id=%d", f.id)
		}
		break
	}
	info := appendKeyBytes(nil, 1, "F150")
	info = appendKeyBytes(info, 2, "pw")
	info = appendKeyVarint(info, 4, securityWPA2)
	if err := writeFrame(hu, idInfo, info); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-got:
		if s.IP != "10.0.0.1" || s.Port != 5288 || s.SSID != "F150" {
			t.Fatalf("setup %+v", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("join not called")
	}
}

func TestHeadUnitThatStartsItselfIsNotAsked(t *testing.T) {
	oldAfter := askAfter
	askAfter = 40 * time.Millisecond
	defer func() { askAfter = oldAfter }()

	hu, phone := net.Pipe()
	defer hu.Close()
	defer phone.Close()
	_ = hu.SetDeadline(time.Now().Add(3 * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = Drive(ctx, phone, func(Setup) error { return nil }) }()

	if err := writeFrame(hu, idVersion, fordVersion); err != nil {
		t.Fatal(err)
	}
	mustFrame(t, hu)
	start := appendKeyBytes(nil, 1, "10.0.0.1")
	start = appendKeyVarint(start, 2, 5277)
	if err := writeFrame(hu, idStart, start); err != nil {
		t.Fatal(err)
	}
	if f := mustFrame(t, hu); f.id != idInfoReq {
		t.Fatalf("id=%d", f.id)
	}
	_ = hu.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	if f, err := readFrame(hu); err == nil {
		t.Fatalf("phone sent id=%d after the head unit started", f.id)
	}
}

// A real phone's order: joined, start response, then the Android Auto
// connection, then the connection status.
func TestStartResponseComesBeforeTheConnection(t *testing.T) {
	hu, phone := net.Pipe()
	defer hu.Close()
	defer phone.Close()
	_ = hu.SetDeadline(time.Now().Add(3 * time.Second))
	connecting := make(chan struct{})
	release := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = DriveSession(ctx, phone, Phone{InstanceID: "abc"}, Session{
			Join: func(Setup) error { return nil },
			Connect: func(Setup) error {
				close(connecting)
				<-release
				return nil
			},
		})
	}()
	start := appendKeyBytes(nil, 1, "10.0.0.1")
	start = appendKeyVarint(start, 2, 5288)
	if err := writeFrame(hu, idStart, start); err != nil {
		t.Fatal(err)
	}
	if f := mustFrame(t, hu); f.id != idInfoReq {
		t.Fatalf("id=%d", f.id)
	}
	info := appendKeyBytes(nil, 1, "F150")
	info = appendKeyBytes(info, 2, "pw")
	info = appendKeyVarint(info, 4, securityWPA2)
	if err := writeFrame(hu, idInfo, info); err != nil {
		t.Fatal(err)
	}
	sr := mustFrame(t, hu)
	fields, _ := parseProto(sr.body)
	if sr.id != idStartR || len(fields) != 1 || fields[0].num != 3 || fields[0].u != 0 {
		t.Fatalf("start response id=%d body=%x", sr.id, sr.body)
	}
	select {
	case <-connecting:
	case <-time.After(2 * time.Second):
		t.Fatal("connect not called after the start response")
	}
	close(release)
	st := mustFrame(t, hu)
	if code, ok := statusCode(st.body); st.id != idConnect || !ok || code != 0 {
		t.Fatalf("status id=%d body=%x", st.id, st.body)
	}
}
