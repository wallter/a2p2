// Package mailwait waits for the mail of one agent, on the side of the program:
// the engine of a2p2 wait and of the wake hook.
//
// Interface: a Wait, whose Next returns when there is mail and whose Report says
// that the agent got it, or a signal of it. What was not reported comes again.
//
// Always:
//   - a wait outlives a restart or an upgrade of the daemon, with longer pauses
//     between the calls the longer it is away;
//   - it starts a daemon that crashed, never one that was stopped;
//   - it ends by itself only with mail, a refusal, or its time.
//
// Knobs: Pace. Which daemon runs, the texts and the exit codes are its caller's.
package mailwait
