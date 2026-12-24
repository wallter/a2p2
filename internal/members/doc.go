// Package members decides who is a member and who is an admin of a room, from
// the signed entries of its log. It is pure: no I/O, clock or storage.
//
// Resolve answers for a set of entries. Machine is what one machine accepts as
// entries arrive: it holds those whose parents are missing and keeps a fork as
// evidence. The rules are in FINDINGS.md and docs/design/03-room-log.md.
//
// Never: let a timer or a signer's clock decide membership, or let arrival
// order matter anywhere but in Machine.
package members
