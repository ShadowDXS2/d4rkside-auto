//go:build linux

package wifi

import (
	"errors"
	"strings"
	"testing"
)

func TestCarConnectionArgs(t *testing.T) {
	args := strings.Join(carAddArgs("F150 Net", "aa:bb:cc:dd:ee:ff", "alarm"), " ")
	for _, want := range []string{
		"save no", "con-name d4rkside-car", "ssid F150 Net",
		"connection.autoconnect no", "802-11-wireless.hidden yes",
		"wifi-sec.key-mgmt wpa-psk", "wifi-sec.psk-flags 2",
		"ipv4.never-default yes", "802-11-wireless.bssid AA:BB:CC:DD:EE:FF",
		"connection.permissions user:alarm",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q in %s", want, args)
		}
	}
	if strings.Contains(args, "psk ") && !strings.Contains(args, "psk-flags") {
		t.Fatal("password on the command line")
	}
}

func TestCarConnectionSkipsABadBSSIDAndRootOwner(t *testing.T) {
	args := strings.Join(carAddArgs("x", "not-a-mac", ""), " ")
	if strings.Contains(args, "bssid") || strings.Contains(args, "permissions") {
		t.Fatal(args)
	}
}

func TestErrorsHideTheNetworkName(t *testing.T) {
	err := hideSSID(errors.New("wifi: nmcli connection: No network with SSID 'F150 Net' found"), "F150 Net")
	if strings.Contains(err.Error(), "F150") {
		t.Fatal(err)
	}
}
