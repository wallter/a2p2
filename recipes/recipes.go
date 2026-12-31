// Package recipes holds the texts that `a2p2 help team` prints: the ways for
// agents to work together. The Markdown files here are the one source.
package recipes

import "embed"

// Formations has one Markdown file for each formation.
//
//go:embed build-and-review.md council.md handoff.md lead-and-workers.md on-call.md person-decisions.md relay.md small-worker.md task-room.md
var Formations embed.FS
