// Package wire is what machines say to each other: requests, answers, refusal codes, limits and their strict decoding,
// plus the transports that carry them and what a listener and a sender pass along a request's context.
// Interface: the message types, their Decode functions, and PullTransport, JoinTransport and their siblings.
// It holds no behaviour and no state: rules about what to do with a message are in internal/node.
// It imports internal/core only: never store, node, peer or an outer layer.
package wire
