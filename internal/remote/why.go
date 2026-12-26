package remote

import "time"

// connectedFor is how long after its last message a computer counts as switched on and connected: longer than the
// minute that a quiet computer waits before it asks for messages again.
const connectedFor = 3 * time.Minute

// why says in words what a state other than ready means, and what to do. It
// says only what this computer knows. c.mu is not held.
func (c *Computers) why(k Known, state string) string {
	switch state {
	case StateNotAllowed:
		return k.Shown() + " does not allow this computer." + c.allowThere()
	case StateTooOld:
		return k.Shown() + " needs a2p2 " + since + " or newer for this: update a2p2 there"
	case StateUnreachable:
		return c.whyUnreachable(k)
	}
	return ""
}

func (c *Computers) allowThere() string {
	return " If it is yours, allow it there, at a terminal: a2p2 allow remote --computer " + c.self
}

func (c *Computers) whyUnreachable(k Known) string {
	c.mu.Lock()
	var last answer
	if s := c.seen[k.ID]; s != nil {
		last = s.last
	}
	c.mu.Unlock()
	var heard time.Time
	if c.Heard != nil {
		heard = c.Heard(k.ID)
	}
	name := k.Shown()
	if !heard.IsZero() && c.now().Sub(heard) < connectedFor {
		switch last.state {
		case StateReady:
			return name + " allowed this computer when it last answered, at " + clock(last.at) + ", and does not let it in now. Messages still" +
				" pass, so it is switched on: the permission there has ended, or the connection is being opened again." + c.allowThere()
		case StateTooOld:
			return c.why(k, StateTooOld)
		}
		return name + " has not let this computer in. Messages pass, so it is switched on: it does not allow this computer, or its a2p2 is older than " +
			since + "." + c.allowThere()
	}
	s := name + " cannot be reached: "
	if heard.IsZero() {
		s += "it is switched off or not connected, or it only connects out and does not allow this computer."
	} else {
		s += "it is switched off or not connected. The last message from it came at " + clock(heard) + "."
	}
	switch last.state {
	case StateReady:
		s += " It allowed this computer when it last answered, at " + clock(last.at) + "."
	case StateNotAllowed:
		s += " It did not allow this computer when it last answered, at " + clock(last.at) + "."
	case StateTooOld:
		s += " Its a2p2 was too old for this when it last answered, at " + clock(last.at) + "."
	}
	return s
}

func clock(t time.Time) string { return t.Local().Format("Jan 02 15:04 MST") }
