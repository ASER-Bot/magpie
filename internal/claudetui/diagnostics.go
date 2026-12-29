package claudetui

import "os"

// Keep screen text available to the state machine but out of errors.
func (s *shim) LastScreen() string {
	if os.Getenv(SingleEnterEnv) == "1" {
		return "screen withheld"
	}
	return s.Term.LastScreen()
}
func (s *shim) diagnosticStatus() string {
	if os.Getenv(SingleEnterEnv) == "1" {
		return ""
	}
	return s.status()
}
