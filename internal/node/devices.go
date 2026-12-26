package node

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

// A phone or tablet that signs in at the door (D233). It shows a code, a person
// types the code at this computer, and the device gets a grant like that of
// another computer. The code only says which device is meant: what lets it in
// is the secret that its browser holds, of which this computer knows the hash.

const (
	// DeviceWait is how long a code counts, MaxDevicesWaiting how many do at a time.
	DeviceWait        = 10 * time.Minute
	MaxDevicesWaiting = 5
	// DeviceUnused ends the grant of a device that nobody uses.
	DeviceUnused = 30 * 24 * time.Hour

	codeLetters = "ABCDEFGHJKMNPQRSTUVWXYZ23456789" // none that look alike
	codeLength  = 6
)

var errNoDevice = grantErr("no device waits with this code. A code works once, for 10 minutes: look at the device, which may show a new one, " +
	"and see with a2p2 remote door that the door is open")

type deviceWaits struct {
	mu    sync.Mutex
	waits []deviceWait
}

type deviceWait struct {
	who, name, code string
	until           time.Time
}

// prune is called with w.mu held.
func (w *deviceWaits) prune(now time.Time) {
	w.waits = slices.DeleteFunc(w.waits, func(d deviceWait) bool { return !now.Before(d.until) })
}

func plainCode(code string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(codeLetters, r) {
			return r
		}
		return -1
	}, strings.ToUpper(code))
}

func (w *deviceWaits) waiting(code string, now time.Time) (deviceWait, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.prune(now)
	for _, d := range w.waits {
		if subtle.ConstantTimeCompare([]byte(d.code), []byte(plainCode(code))) == 1 {
			return d, nil
		}
	}
	return deviceWait{}, errNoDevice
}

func (w *deviceWaits) take(code string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(w.waits)
	w.waits = slices.DeleteFunc(w.waits, func(d deviceWait) bool { return d.code == plainCode(code) })
	return len(w.waits) < n
}

func newDeviceCode() string {
	out := make([]byte, 0, codeLength)
	b := make([]byte, 1)
	for len(out) < codeLength {
		_, _ = rand.Read(b)
		// Only whole multiples, so that every letter is as likely.
		if n := int(b[0]); n < 256/len(codeLetters)*len(codeLetters) {
			out = append(out, codeLetters[n%len(codeLetters)])
		}
	}
	return string(out)
}

// WaitingDevice gives the code of the device whose secret has the hash who.
func (b *GrantBook) WaitingDevice(who string) (code string, until time.Time, ok bool) {
	w := &b.devices
	w.mu.Lock()
	defer w.mu.Unlock()
	w.prune(b.o.Now())
	for _, d := range w.waits {
		if d.who == who {
			return d.code[:codeLength/2] + "-" + d.code[codeLength/2:], d.until, true
		}
	}
	return "", time.Time{}, false
}

// AskDevice has a device wait for a person here. It reports false if enough wait.
func (b *GrantBook) AskDevice(who, name string) bool {
	w := &b.devices
	w.mu.Lock()
	defer w.mu.Unlock()
	now := b.o.Now()
	w.prune(now)
	if len(w.waits) >= MaxDevicesWaiting {
		return false
	}
	code := newDeviceCode()
	for slices.ContainsFunc(w.waits, func(d deviceWait) bool { return d.code == code }) {
		code = newDeviceCode()
	}
	w.waits = append(w.waits, deviceWait{who: who, name: name, code: code, until: now.Add(DeviceWait)})
	return true
}

// ForgetWaitingDevices ends every code.
func (b *GrantBook) ForgetWaitingDevices() {
	b.devices.mu.Lock()
	defer b.devices.mu.Unlock()
	b.devices.waits = nil
}

// Device is a device that is signed in now.
type Device struct {
	ID    string // of its grant: how requests and the log name it
	Until time.Time
	May   []remote.Right
}

// Device gives the device whose secret has the hash who, if its grant counts now.
func (b *GrantBook) Device(ctx context.Context, who string) (Device, bool, error) {
	open, err := b.o.Store.OpenGrants(ctx)
	if err != nil {
		return Device{}, false, err
	}
	for _, g := range open {
		if g.Kind == store.GrantDevice && subtle.ConstantTimeCompare([]byte(g.Who), []byte(who)) == 1 && b.inEffect(g) {
			return Device{ID: g.ID, Until: g.Until, May: remote.SplitRights(g.May)}, true, nil
		}
	}
	return Device{}, false, nil
}

// Devices counts the devices that are signed in.
func (b *GrantBook) Devices(ctx context.Context) (int, error) {
	all, err := b.granted(ctx)
	return len(slices.DeleteFunc(all, func(who string) bool { return !strings.HasPrefix(who, GrantPrefix) })), err
}

// SignOutDevice ends the grant id for the device that has it.
func (b *GrantBook) SignOutDevice(ctx context.Context, id string) error {
	ended, err := b.o.Store.SettleGrants(ctx, b.o.Now(), func(g store.Grant) string {
		if g.Kind == store.GrantDevice && g.ID == id {
			return store.EndedSignedOut
		}
		return ""
	})
	if err != nil {
		return err
	}
	logEndedGrants(ended)
	return b.grantsChanged(ctx)
}

// deviceNames names the devices of the log by the ids of their grants.
func (b *GrantBook) deviceNames(ctx context.Context) (map[string]string, error) {
	gs, err := b.o.Store.Grants(ctx)
	names := map[string]string{}
	for _, g := range gs {
		if g.Kind == store.GrantDevice {
			names[g.ID] = "device " + deviceName(g.Name) + " (" + g.ID + ")"
		}
	}
	return names, err
}
