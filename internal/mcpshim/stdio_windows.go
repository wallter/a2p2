package mcpshim

import "errors"

// Windows cannot replace a process: Program.Replace is nil there and nothing
// below runs.
var errNoReplace = errors.New("not on Windows")

func stdinReady() error { return errNoReplace }

func readStdin([]byte) (int, error) { return 0, errNoReplace }

func inherit(string, []byte) (string, func(), error) { return "", nil, errNoReplace }
