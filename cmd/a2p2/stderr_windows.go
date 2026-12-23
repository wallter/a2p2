package main

import "os"

// stderrFile is stderr: Windows has no SIGPIPE.
func stderrFile() *os.File { return os.Stderr }
