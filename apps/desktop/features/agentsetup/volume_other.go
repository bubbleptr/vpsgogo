//go:build !darwin

package agentsetup

// isReadOnlyVolume is for macOS's disk images; elsewhere nothing under
// /Volumes is one.
func isReadOnlyVolume(string) bool { return false }
