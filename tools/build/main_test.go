package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindToolPrefersEnvironmentVariable(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "tool.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUMISTAR_TEST_TOOL", exe)
	got, err := findTool("LUMISTAR_TEST_TOOL", "no-such-tool-xyz", nil)
	if err != nil || got != exe {
		t.Fatalf("got %q, %v; want %q", got, err, exe)
	}
}

func TestFindToolUsesFallbackFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tool.exe"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUMISTAR_TEST_TOOL", "")
	got, err := findTool("LUMISTAR_TEST_TOOL", "tool.exe", []string{dir})
	if err != nil || got != filepath.Join(dir, "tool.exe") {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindToolReportsMissingTool(t *testing.T) {
	t.Setenv("LUMISTAR_TEST_TOOL", "")
	if _, err := findTool("LUMISTAR_TEST_TOOL", "no-such-tool-xyz", nil); err == nil {
		t.Fatal("expected an error for a missing tool")
	}
}
