// Package harness connects a2p2 to the coding agents on this computer.
//
// Interface: Install, Uninstall, Doctor and Names; for a running hook, HookWith,
// HookOutput, ReadWakeCall, Wakes and SessionOf; for a permission prompt,
// PromptInput and PromptAnswer.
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
//   - approve a tool by itself: PromptAnswer only passes on what a person chose;
//   - put a sender's text or name into what a hook tells the model.
package harness
