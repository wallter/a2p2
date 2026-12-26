package remote

import (
	"context"
	"encoding/json"
	"slices"
	"time"
)

// elsewhereLimit bounds an operation that goes on to another computer, whose
// caller has a shorter limit of its own.
const elsewhereLimit = 45 * time.Second

// Door answers the devices that signed in at this computer. Everything goes
// through the checks and the log of Serve. A device can also use the computers
// that allow this one: then both must allow it, this computer the device and
// the other one this computer.
type Door struct {
	sv     *server
	self   Known
	others *Computers
}

func NewDoor(h Host, self Known, others *Computers) *Door {
	return &Door{sv: newServer(h), self: self, others: others}
}

// Do has computer, this one or another, do q for device, which is the id of its
// grant. An error is a *Refused.
func (d *Door) Do(ctx context.Context, device, computer string, q Request) (json.RawMessage, error) {
	limit := Timeout
	if computer != d.self.ID {
		limit = elsewhereLimit
	}
	r := d.sv.serve(ctx, device, q, limit, func(op Op) Handler {
		if computer == d.self.ID {
			return d.sv.h.Handlers[op.Name]
		}
		return func(ctx context.Context, a Ask) (Done, error) { return d.elsewhere(ctx, computer, op, a) }
	})
	if r.Code == CodeNotAllowed && r.Error == notAllowed.Error {
		if op, _ := Find(q.Op); op.Needs == Approve {
			return nil, &Refused{CodeNotAllowed, "a permission prompt cannot be answered from a phone or tablet"}
		}
		return nil, &Refused{CodeNotAllowed, "this device may read here, not write"}
	}
	if r.Code != "" {
		return nil, &Refused{r.Code, r.Error}
	}
	return r.Result, nil
}

func (d *Door) elsewhere(ctx context.Context, computer string, op Op, a Ask) (Done, error) {
	k, err := d.others.withID(computer)
	if err != nil {
		return Done{}, err
	}
	done := Done{About: "at " + k.Name + " (" + k.ID[:min(8, len(k.ID))] + ")"}
	q := Request{Op: op.Name, Args: a.Args}
	if op.Needs == Write {
		q.Key = WriteKey("device", a.Key)
	}
	b, err := d.others.ask(ctx, k, q)
	if err == nil && op.Name == "status" {
		b, err = lessRights(b, a.May)
	}
	if op.Needs == Write {
		var was struct {
			Already bool `json:"already"`
		}
		done.Again = json.Unmarshal(b, &was) == nil && was.Already
	}
	done.Result = b
	return done, err
}

// lessRights leaves of the rights that a status names those that the device has too.
func lessRights(status json.RawMessage, may []Right) (json.RawMessage, error) {
	var all map[string]json.RawMessage
	var there []Right
	if err := json.Unmarshal(status, &all); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(all["may"], &there)
	if !slices.Contains(may, Approve) {
		delete(all, "prompts")
	}
	var err error
	if all["may"], err = json.Marshal(both(there, may)); err != nil {
		return nil, err
	}
	return json.Marshal(all)
}

func both(a, b []Right) []Right {
	return slices.DeleteFunc(slices.Clone(a), func(r Right) bool { return !slices.Contains(b, r) })
}

// List gives this computer and then the others, each with what a device that
// may do so much here can do there.
func (d *Door) List(ctx context.Context, may []Right, again bool) []Computer {
	out := []Computer{{Known: d.self, State: StateReady, May: may}}
	for _, c := range d.others.List(ctx, again) {
		c.May = both(c.May, may)
		out = append(out, c)
	}
	return out
}
