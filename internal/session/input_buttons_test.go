package session

import "testing"

func TestHandshakeButtonsAcceptsEverything(t *testing.T) {
	got := handshakeButtons(nil)
	for _, h := range huInputs {
		if !containsInt(got, h.Code) {
			t.Fatalf("missing %d %s in %v", h.Code, h.Name, got)
		}
	}
	for _, c := range []int{5, 6, 85, 87, 88, 126, 127} {
		if !containsInt(got, c) {
			t.Fatalf("missing media/call %d in %v", c, got)
		}
	}
}

// D4RKSIDE: what the car listed is what is asked for. The list is the
// F-150's own.
func TestHandshakeButtonsAsksForWhatTheCarListed(t *testing.T) {
	ford := []int{84, 85, 87, 88, 126, 127, 65537, 65538, 65540}
	got := handshakeButtons(ford)
	if len(got) != len(ford) {
		t.Fatalf("asked for %v, the car listed %v", got, ford)
	}
	for i, c := range ford {
		if got[i] != c {
			t.Fatalf("asked for %v, the car listed %v", got, ford)
		}
	}
	// A key the car did not list is not asked for, however well it is known.
	for _, c := range []int{1, 3, 19, 231} {
		if containsInt(got, c) {
			t.Fatalf("asked for %d, which the car does not have: %v", c, got)
		}
	}
}

func TestHandshakeButtonsKeepsACarsOwnKeysAndTidiesTheList(t *testing.T) {
	// 200 is no key this program knows; the car listed it, so it is the
	// car's to send. Repeats and nonsense are dropped, and the order is
	// the numbers' own.
	got := handshakeButtons([]int{87, 200, 87, 0, -4, 85})
	want := []int{85, 87, 200}
	if len(got) != len(want) {
		t.Fatalf("%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v, want %v", got, want)
		}
	}
	// A list of nothing usable is no list.
	if all := handshakeButtons([]int{0, -1}); !containsInt(all, 87) || !containsInt(all, 3) {
		t.Fatalf("no list should ask for everything known: %v", all)
	}
}

func TestBindingStatusIsRead(t *testing.T) {
	if s := bindingSaid([]byte{0x08, 0x00}); s != "ok" {
		t.Fatalf("status 0: %q", s)
	}
	if st, ok := bindingStatus([]byte{0x08, 0x01}); !ok || st != 1 {
		t.Fatalf("status 1: %v %v", st, ok)
	}
	if s := bindingSaid([]byte{0x08, 0x01}); s == "ok" {
		t.Fatal("a refusal was read as ok")
	}
	if s := bindingSaid(nil); s == "ok" {
		t.Fatal("an empty reply was read as ok")
	}
}

func TestHandshakeBodyIsPacked(t *testing.T) {
	body := handshakeBody([]int{85, 87, 65536})
	if len(body) < 2 || body[0] != 0x0a {
		t.Fatalf("want one packed field 1, got %x", body)
	}
	got := parsePackedVarints(body[2:])
	if len(got) != 3 || got[0] != 85 || got[1] != 87 || got[2] != 65536 {
		t.Fatalf("%v from %x", got, body)
	}
}

func TestHuInputName(t *testing.T) {
	n, ok := HuInputName(87)
	if !ok || n != "next" {
		t.Fatalf("87 → %q %v", n, ok)
	}
	n, ok = HuInputName(85)
	if !ok || n != "playpause" {
		t.Fatalf("85 → %q %v", n, ok)
	}
	n, ok = HuInputName(127)
	if !ok || n != "pause" {
		t.Fatalf("127 → %q %v", n, ok)
	}
	if _, ok := HuInputName(99); ok {
		t.Fatal("99 should be unknown")
	}
	if n, ok := HuInputName(82); !ok || n != "menu" {
		t.Fatalf("android menu %q %v", n, ok)
	}
	if n, ok := HuInputName(126); !ok || n != "play" {
		t.Fatalf("play %q %v", n, ok)
	}
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
