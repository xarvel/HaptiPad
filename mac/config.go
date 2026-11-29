package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"time"
)

// configDir holds config.json (this Mac's id and the paired phones' keys). HAPTIPAD_HOME overrides it.
func configDir() string {
	if env := os.Getenv("HAPTIPAD_HOME"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "HaptiPad")
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "haptipad")
	}
	return filepath.Join(home, ".config", "haptipad")
}

type pairedPhone struct {
	Key    [32]byte
	Name   string
	Paired time.Time
}

// Config is this Mac's id and the pairing key of every paired phone (the PIN is not kept: each
// pairing window has its own). config.json is mode 0600: the keys in it let a phone connect.
type Config struct {
	mu     sync.Mutex
	path   string
	macID  [16]byte
	phones map[uint64]pairedPhone
}

type configJSON struct {
	Version int         `json:"version"`
	MacID   string      `json:"macId"`
	Phones  []phoneJSON `json:"phones"`
}

type phoneJSON struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Name   string `json:"name"`
	Paired string `json:"paired"`
}

// loadConfig reads config.json. A version 1 file (a PIN, phones trusted by id) gives no paired
// phones: every phone pairs again with the new protocol.
func loadConfig(path string) *Config {
	c := &Config{path: path, phones: map[uint64]pairedPhone{}}
	dirty := false
	var f configJSON
	data, err := os.ReadFile(path)
	if err == nil && json.Unmarshal(data, &f) != nil {
		_ = os.WriteFile(path+".bad", data, 0o600) // damaged: kept for a look, a fresh one is written
	}
	if err == nil && json.Unmarshal(data, &f) == nil && f.Version >= 2 {
		if id, err := hex.DecodeString(f.MacID); err == nil && len(id) == 16 {
			copy(c.macID[:], id)
		}
		for _, p := range f.Phones {
			id, err1 := strconv.ParseUint(p.ID, 16, 64)
			key, err2 := base64.StdEncoding.DecodeString(p.Key)
			if err1 != nil || err2 != nil || len(key) != 32 {
				dirty = true
				continue
			}
			pp := pairedPhone{Name: p.Name}
			copy(pp.Key[:], key)
			pp.Paired, _ = time.Parse(time.RFC3339, p.Paired)
			c.phones[id] = pp
		}
	}
	if c.macID == [16]byte{} {
		rand.Read(c.macID[:])
		dirty = true
	}
	if dirty || err != nil {
		c.saveLocked()
	}
	excludeFromBackups(filepath.Dir(path))
	return c
}

// excludeFromBackups keeps the keys out of Time Machine (macOS only; errors do not matter).
func excludeFromBackups(dir string) {
	if runtime.GOOS == "darwin" {
		_ = exec.Command("/usr/bin/tmutil", "addexclusion", dir).Run()
	}
}

// pinDisplay is a PIN for people: "123 456".
func pinDisplay(pin string) string {
	if len(pin) != 6 {
		return pin
	}
	return pin[:3] + " " + pin[3:]
}

func (c *Config) MacID() [16]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.macID
}

// PhoneKey is the pairing key of a paired phone.
func (c *Config) PhoneKey(id uint64) ([32]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.phones[id]
	return p.Key, ok
}

// AddPhone stores a phone that just paired (or paired again).
func (c *Config) AddPhone(id uint64, key [32]byte, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.phones[id] = pairedPhone{Key: key, Name: name, Paired: time.Now().UTC().Truncate(time.Second)}
	c.saveLocked()
}

// ForgetPhone drops one phone's pairing key.
func (c *Config) ForgetPhone(id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.phones, id)
	c.saveLocked()
}

// PairedPhone is a phone as the menu lists it.
type PairedPhone struct {
	ID     uint64
	Name   string
	Paired time.Time
}

// Phones lists the paired phones, the newest first.
func (c *Config) Phones() []PairedPhone {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]PairedPhone, 0, len(c.phones))
	for id, p := range c.phones {
		out = append(out, PairedPhone{id, p.Name, p.Paired})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Paired.Equal(out[j].Paired) {
			return out[i].Paired.After(out[j].Paired)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// peekPhoneCount reads how many phones a config file lists, without writing anything (-1: unreadable).
func peekPhoneCount(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return -1
	}
	var f configJSON
	if json.Unmarshal(data, &f) != nil {
		return -1
	}
	return len(f.Phones)
}

func (c *Config) PhoneCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.phones)
}

// ForgetAll drops every pairing key: each phone has to enter the PIN again.
func (c *Config) ForgetAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.phones)
	c.saveLocked()
}

func (c *Config) saveLocked() {
	ids := make([]uint64, 0, len(c.phones))
	for id := range c.phones {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	f := configJSON{Version: 2, MacID: hex.EncodeToString(c.macID[:]), Phones: []phoneJSON{}}
	for _, id := range ids {
		p := c.phones[id]
		paired := ""
		if !p.Paired.IsZero() {
			paired = p.Paired.Format(time.RFC3339)
		}
		f.Phones = append(f.Phones, phoneJSON{fmt.Sprintf("%016x", id), base64.StdEncoding.EncodeToString(p.Key[:]), p.Name, paired})
	}
	data, _ := json.MarshalIndent(f, "", "  ")
	_ = writeFileAtomic(c.path, append(data, '\n'), 0o600) // a read-only disk only costs pairing again
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// a fresh file, so the keys never sit in a leftover .tmp with wider permissions
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm) // the umask may have taken bits away
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
