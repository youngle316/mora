package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HLCClock generates strictly monotonic Hybrid Logical Clock timestamps formatted as
// "<13-digit-unix-ms>-<4-hex-counter>-<deviceID>" so lexicographical string order
// defines a deterministic total order across offline devices.
type HLCClock struct {
	mu       sync.Mutex
	deviceID string
	lastMS   int64
	counter  uint16
	nowFn    func() int64
}

// NewHLCClock initializes a clock for deviceID, optionally seeding from a previously persisted HLC.
func NewHLCClock(deviceID, seedHLC string) *HLCClock {
	c := &HLCClock{
		deviceID: deviceID,
		nowFn:    func() int64 { return time.Now().UnixMilli() },
	}
	if ms, ctr, _, ok := ParseHLC(seedHLC); ok {
		c.lastMS = ms
		c.counter = ctr
	}
	return c
}

// DeviceID returns the clock's node identifier.
func (c *HLCClock) DeviceID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deviceID
}

// Next issues the next strictly greater HLC timestamp for a local mutation.
func (c *HLCClock) Next() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	phys := c.nowFn()
	if phys > c.lastMS {
		c.lastMS = phys
		c.counter = 0
	} else {
		c.counter++
	}
	return formatHLC(c.lastMS, c.counter, c.deviceID)
}

// Observe merges a remote HLC into the local clock so subsequent local mutations
// always sort strictly after remote events that have already been seen.
func (c *HLCClock) Observe(remote string) {
	rMS, rCtr, _, ok := ParseHLC(remote)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	phys := c.nowFn()
	switch {
	case phys > c.lastMS && phys > rMS:
		c.lastMS = phys
		c.counter = 0
	case c.lastMS == rMS:
		if rCtr > c.counter {
			c.counter = rCtr
		}
	case rMS > c.lastMS:
		c.lastMS = rMS
		c.counter = rCtr
	}
}

// Last returns the current highest HLC value seen or emitted by this clock.
func (c *HLCClock) Last() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastMS == 0 {
		return ""
	}
	return formatHLC(c.lastMS, c.counter, c.deviceID)
}

func formatHLC(ms int64, counter uint16, deviceID string) string {
	if ms < 0 {
		ms = 0
	}
	return fmt.Sprintf("%013d-%04x-%s", ms, counter, deviceID)
}

// ParseHLC parses an HLC string into (unixMS, counter, deviceID, ok).
func ParseHLC(s string) (int64, uint16, string, bool) {
	if s == "" {
		return 0, 0, "", false
	}
	parts := strings.SplitN(s, "-", 3)
	if len(parts) != 3 {
		return 0, 0, "", false
	}
	ms, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, "", false
	}
	ctr, err := strconv.ParseUint(parts[1], 16, 16)
	if err != nil {
		return 0, 0, "", false
	}
	if parts[2] == "" {
		return 0, 0, "", false
	}
	return ms, uint16(ctr), parts[2], true
}

// CompareHLC compares two HLC strings chronologically with deterministic device tie-breaking.
// Empty HLC sorts before any valid HLC.
func CompareHLC(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	if a < b {
		return -1
	}
	return 1
}

func generateDeviceID() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("dev%x", time.Now().UnixNano()&0xffffffffffff)
	}
	return hex.EncodeToString(buf[:])
}
