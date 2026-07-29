package tool

import "testing"

func TestAccessModeFor(t *testing.T) {
	for _, name := range []string{SearchToolsName, "read_file", "glob", "grep"} {
		if got := AccessModeFor(name); got != AccessRead {
			t.Fatalf("%s = %s，期望 read", name, got)
		}
	}
	for _, name := range []string{"write_file", "edit_file", "bash", "", "unknown"} {
		if got := AccessModeFor(name); got != AccessWrite {
			t.Fatalf("%q = %s，期望 write", name, got)
		}
	}
}
