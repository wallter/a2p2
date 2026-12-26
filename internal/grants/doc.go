// Package grants is what the person of this computer decided about Remote
// Control: which other computers and devices may see and write here, until when,
// and whether the door for a phone is open. It holds the rules and their words
// for a person; the rows are in internal/store.
//
// Interface: Book. Offer says in words what a grant would allow and Give stores
// what was read; UseConfig, Settle, Stop and Dismiss change grants; List, Shown,
// Rights, Computers, SomebodyMay, Device and Devices ask; Note and Log keep the
// log of use. AskDevice and WaitingDevice carry the code that a device shows.
// CheckDoor, SaveDoor and LoadDoor are for the setting of the door.
//
// Always:
//   - who may do something is asked for each request anew, and nothing is
//     allowed by default, by a shared room or by a message;
//   - a computer has rights only while it shares a room with this one;
//   - a clock that is set back makes no grant longer;
//   - names in a text for a person are escaped, and no text or log line holds
//     the hash of a device's secret.
//
// Knobs: DefaultTime, MaxTime, DeviceWait, MaxDevicesWaiting, DeviceUnused and
// DefaultDoorPort. It imports core, display, remote and store only.
package grants
