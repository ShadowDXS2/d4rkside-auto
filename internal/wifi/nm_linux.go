//go:build linux

package wifi

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strings"
	"time"
)

// carConnection is the NetworkManager connection made for the head unit's
// network. It lives only in memory (save no), belongs to the daemon's user,
// never connects on its own, never becomes the default route, and is deleted
// when the session ends, so the phone keeps mobile data as its internet and
// returns to its own Wi-Fi afterwards.
const carConnection = "d4rkside-car"

var macRe = regexp.MustCompile(`^(?i)[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

// usesNetworkManager reports whether NetworkManager runs on this phone.
func usesNetworkManager(ctx context.Context) bool {
	if _, err := exec.LookPath("nmcli"); err != nil {
		return false
	}
	out, err := nmcli(ctx, nil, "-t", "-f", "RUNNING", "general")
	return err == nil && strings.TrimSpace(out) == "running"
}

// nmJoin joins the head unit's WPA2 network through NetworkManager. The
// password goes to nmcli on stdin as a secrets file, never on its command
// line, and the network name is kept out of every error it returns.
func nmJoin(ctx context.Context, ssid, pass, bssid string) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	nmDelete(ctx)
	args := carAddArgs(ssid, bssid, currentUser())
	if _, err := nmcli(ctx, nil, args...); err != nil {
		return hideSSID(err, ssid)
	}
	secrets := []byte("802-11-wireless-security.psk:" + pass + "\n")
	var last error
	for i := 0; i < 3; i++ {
		_, last = nmcli(ctx, secrets, "--wait", "30", "connection", "up", "id", carConnection, "passwd-file", "/dev/stdin")
		if last == nil {
			return nil
		}
		if ctx.Err() != nil {
			break
		}
		log.Printf("wifi: car network not joined yet, trying again")
		_, _ = nmcli(ctx, nil, "device", "wifi", "rescan")
		time.Sleep(2 * time.Second)
	}
	nmDelete(context.Background())
	return hideSSID(last, ssid)
}

// carAddArgs builds the nmcli arguments that create the connection.
func carAddArgs(ssid, bssid, owner string) []string {
	args := []string{"connection", "add", "save", "no", "type", "wifi",
		"con-name", carConnection, "ssid", ssid,
		"connection.autoconnect", "no",
		"802-11-wireless.hidden", "yes",
		"wifi-sec.key-mgmt", "wpa-psk",
		"wifi-sec.psk-flags", "2",
		"ipv4.method", "auto", "ipv4.never-default", "yes",
		"ipv6.method", "disabled",
	}
	if b := strings.TrimSpace(bssid); macRe.MatchString(b) {
		args = append(args, "802-11-wireless.bssid", strings.ToUpper(b))
	}
	if owner != "" {
		args = append(args, "connection.permissions", "user:"+owner)
	}
	return args
}

// nmLeave takes the phone off the head unit's network.
func nmLeave() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	nmDelete(ctx)
}

func nmDelete(ctx context.Context) {
	_, _ = nmcli(ctx, nil, "connection", "delete", "id", carConnection)
}

// currentUser names the owner for connection.permissions. Root makes a
// system connection and needs none.
func currentUser() string {
	if os.Geteuid() == 0 {
		return ""
	}
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return u.Username
}

func hideSSID(err error, ssid string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if ssid != "" {
		msg = strings.ReplaceAll(msg, ssid, "<car network>")
	}
	return fmt.Errorf("%s", msg)
}

func nmcli(ctx context.Context, stdin []byte, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "nmcli", args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("wifi: nmcli %s: %s", args[0], msg)
	}
	return out.String(), nil
}
