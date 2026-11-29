package wpp

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadInstanceID returns this install's wireless instance id, creating it on
// first use: a random UUID kept in $XDG_STATE_HOME/cargadgetd/wpp-instance-id
// (default ~/.local/state). It names this phone to head units across
// sessions, as Android Auto's instance id does. It is not derived from any
// hardware identifier.
func LoadInstanceID() (string, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return loadInstanceID(filepath.Join(dir, "cargadgetd", "wpp-instance-id"))
}

func loadInstanceID(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(b)); id != "" {
			return id, nil
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	var u [16]byte
	if _, err := rand.Read(u[:]); err != nil {
		return "", err
	}
	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	return id, nil
}
