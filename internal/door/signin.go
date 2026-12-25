package door

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/web"
)

const (
	// The cookie holds the secret of the device. The prefix makes the browser
	// take it only from this very name, over HTTPS.
	cookieName  = "__Host-a2p2_device"
	secretBytes = 32
	// cookieLife is about the most that browsers keep; the grant ends sooner.
	cookieLife = 400 * 24 * time.Hour

	maxTokens = 64
)

// What the sign-in page is told.
const (
	stateIn      = "in"
	stateWaiting = "waiting"
	stateOut     = "out"
	stateFull    = "full"
)

type signinReply struct {
	State   string `json:"state"`
	Code    string `json:"code,omitempty"`
	Seconds int    `json:"seconds,omitempty"` // that the code still counts
}

// secretOf gives the hash of the secret in the cookie, or nothing.
func secretOf(r *http.Request) string {
	if cs := r.CookiesNamed(cookieName); len(cs) == 1 && len(cs[0].Value) == 2*secretBytes {
		return web.HashOf(cs[0].Value)
	}
	return ""
}

func setCookie(w http.ResponseWriter, value string, life time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, Path: "/", MaxAge: int(life / time.Second),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

// signin says how far the sign-in of this browser is, and with "new" gives it a
// secret and a code if it has none.
func (d *Door) signin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		New bool `json:"new"`
	}
	if !web.JSONBody(w, r) {
		return
	}
	if err := web.Decode(r, &in); err != nil {
		web.WriteErr(w, r, err)
		return
	}
	who := secretOf(r)
	if who != "" {
		switch _, ok, err := d.o.Surface.Device(r.Context(), who); {
		case err != nil:
			web.WriteErr(w, r, err)
			return
		case ok:
			web.WriteJSON(w, 200, signinReply{State: stateIn})
			return
		case d.waits(w, who):
			return
		}
	}
	if !in.New {
		web.WriteJSON(w, 200, signinReply{State: stateOut})
		return
	}
	secret := web.Random(secretBytes)
	if who = web.HashOf(secret); !d.o.Surface.AskDevice(who, deviceName(r)) {
		web.WriteJSON(w, 200, signinReply{State: stateFull})
		return
	}
	setCookie(w, secret, cookieLife)
	d.waits(w, who)
}

func (d *Door) waits(w http.ResponseWriter, who string) bool {
	code, until, ok := d.o.Surface.WaitingDevice(who)
	if ok {
		web.WriteJSON(w, 200, signinReply{State: stateWaiting, Code: code, Seconds: int(time.Until(until) / time.Second)})
	}
	return ok
}

// session gives a tab of a signed-in device the short token that every call
// needs beside the cookie. This is all that the cookie alone can get.
func (d *Door) session(w http.ResponseWriter, r *http.Request) {
	if !web.JSONBody(w, r) {
		return
	}
	who := secretOf(r)
	dev, ok, err := d.o.Surface.Device(r.Context(), who)
	switch {
	case err != nil:
		web.WriteErr(w, r, err)
	case !ok:
		signedOut(w)
	default:
		web.WriteJSON(w, 200, map[string]string{"session": d.tokens.add(who, dev.ID), "run": d.run})
	}
}

func signedOut(w http.ResponseWriter) {
	web.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "this device is not signed in"})
}

// signout ends the grant of the device that asks.
func (d *Door) signout(w http.ResponseWriter, r *http.Request) {
	if !web.JSONBody(w, r) {
		return
	}
	_, id, ok := d.tokens.device(r)
	if !ok {
		signedOut(w)
		return
	}
	if err := d.o.Surface.SignOutDevice(r.Context(), id); err != nil {
		web.WriteErr(w, r, err)
		return
	}
	setCookie(w, "", -time.Second)
	web.WriteJSON(w, 200, signinReply{State: stateOut})
}

// tokens are those of the open tabs, by their hashes. They end with the daemon;
// the page then gets a new one for its cookie.
type tokens struct {
	mu  sync.Mutex
	of  map[string]token
	age []string
}

type token struct{ who, device string } // the hash of the secret, and the grant

func (t *tokens) add(who, device string) string {
	tok := web.Random(24)
	h := web.HashOf(tok)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.of == nil {
		t.of = map[string]token{}
	}
	if len(t.age) >= maxTokens {
		delete(t.of, t.age[0])
		t.age = t.age[1:]
	}
	t.of[h] = token{who, device}
	t.age = append(t.age, h)
	return tok
}

// device gives the grant for which both the token and the cookie of r are.
func (t *tokens) device(r *http.Request) (who, device string, ok bool) {
	got, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	who = secretOf(r)
	if !bearer || who == "" {
		return "", "", false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	x, ok := t.of[web.HashOf(got)]
	return x.who, x.device, ok && x.who == who
}

// deviceName says in our own words what the browser claims to be, and from
// which address the proxy says it comes. It helps a person to recognize the
// device and proves nothing.
func deviceName(r *http.Request) string {
	agent := r.UserAgent()
	first := func(words [][2]string, other string) string {
		for _, w := range words {
			if strings.Contains(agent, w[0]) {
				return w[1]
			}
		}
		return other
	}
	kind := first([][2]string{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Macintosh", "Mac or iPad"},
		{"Windows", "Windows"}, {"CrOS", "Chromebook"}, {"Linux", "Linux"}}, "unknown device")
	browser := first([][2]string{{"Edg", "Edge"}, {"SamsungBrowser", "Samsung Internet"}, {"Firefox", "Firefox"}, {"FxiOS", "Firefox"},
		{"Chrome", "Chrome"}, {"CriOS", "Chrome"}, {"Safari", "Safari"}}, "unknown browser")
	from := "an address the proxy did not name"
	if all := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ","); len(all) > 0 {
		if a, err := netip.ParseAddr(strings.TrimSpace(all[len(all)-1])); err == nil {
			from = a.WithZone("").String()
		}
	}
	return kind + ", " + browser + ", from " + from
}
