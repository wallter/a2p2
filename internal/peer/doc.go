// Package peer is how machines reach each other: the machine key, pinned mutual
// TLS 1.3 with a session proof, and the join, pull, dial-back, file and
// control routes under /p/v3 with their clients.
//
// Serve runs the listener for a Handler; JoinClient, PullClient, FileClient and
// the other clients call it. Control is the remote control route, both ways.
// PROTOCOL sections 4, 4c and 5 give the wire format.
//
// Never: take the requesting machine from anything but the connection's proved
// key, or read a body or serve a caller without a limit.
package peer
