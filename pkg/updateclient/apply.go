package updateclient

// ApplyOptions describes how to replace the running executable with a
// downloaded update. NewBinaryPath must be the raw executable/binary file
// (not a zip or installer).
type ApplyOptions struct {
	ExecutablePath string
	NewBinaryPath  string
	ExtraArgs      []string
}

// ApplyAndRestart replaces the running executable with NewBinaryPath and
// restarts it. On success it does not return (Windows exits the process after
// launching a helper script; Unix execs the new binary).
