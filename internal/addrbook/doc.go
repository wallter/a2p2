// Package addrbook holds the addresses of the other machines and the rules for which of them this machine dials.
// Interface: Book (learn, list, mark as worked or failed, persist), DialTargets, Refusal, SourceGroup and Recent.
// What another machine says about an address is never dialled unchecked; an address a person gave is.
// Behaviour that acts on the book (pulls, probes, texts about them) is in internal/node.
// It imports internal/core, internal/store and internal/wire: never node, peer or an outer layer.
package addrbook
