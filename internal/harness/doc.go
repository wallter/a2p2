// Package harness connects a2p2 to the coding agents on this computer.
//
// Interface: Install, Uninstall, Doctor and Names; RunHook for everything that an
// installed hook or plugin does while the harness runs: the unread notice, the
// wake and a permission prompt; Watch, which wakes with a program that the person
// chose; MailWakes and SessionOf for what a session is told of itself.
//
// A harness with a hook file (claude.go, codex.go, agy.go) declares a spec: its
// settings and MCP files, the flags of its mcp command, the event that tells of
// unread mail and the events that wake. A harness without (opencode.go, pi.go,
// hermes.go) declares a fileAdapter: how to add, remove, find and put back the
// a2p2 entry in its settings, and the plugin files that wake it.
//
// Never:
//   - change what is not a2p2's in a settings file, or edit one it cannot read;
//   - change a file without the means to undo it: a .a2p2.bak copy, or a
//     .a2p2.new mark on a file that install created;
//   - restore that copy over later changes, or remove without an install record;
//   - replace a file that changed since it was read, or follow a symlink where a
//     backup or mark goes;
//   - overwrite or remove a plugin file that a2p2 did not write;
//   - approve a tool by itself: promptAnswer only passes on what a person chose;
//   - fail a hook because of a2p2: without a daemon or an answer the session goes on;
//   - put a sender's text or name into what a hook tells the model.
package harness
