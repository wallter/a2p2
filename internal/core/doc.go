// Package core defines what machines sign and exchange: records, room log
// entries and invite tokens, with their labels and limits. It does no I/O.
//
// The New, Parse and FromParts functions make Record and Entry values. Those
// that read bytes from outside check the signature and the strict form of the
// JSON; the Stored ones read what this machine checked before.
//
// Never: accept a second spelling of the same signed value, change a signed
// header, or give an agent label any authority.
package core
