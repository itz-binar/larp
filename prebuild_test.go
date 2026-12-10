//go:build !windows

package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupFake(t *testing.T, script string) paths {
	dir := t.TempDir()
	root := filepath.Join(dir, "Larp")
	game := filepath.Join(dir, "Game")
	os.MkdirAll(filepath.Join(root, "bin"), 0o755)
	os.MkdirAll(game, 0o755)
	os.WriteFile(filepath.Join(game, TitleExe), nil, 0o644)
	os.WriteFile(filepath.Join(game, "shaders.rpf"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "game-dir.txt"), []byte(game+"\r\n"), 0o644)
	os.WriteFile(filepath.Join(root, "bin", "KRD.exe"), []byte(script), 0o755)
	return newPaths(root)
}

func TestPrebuildFallsThroughForms(t *testing.T) {
	// Takes only "translate --verbose <file>"; writes cache files like a real cache would.
	p := setupFake(t, `#!/bin/sh
if [ "$1" = "shader-info" ]; then echo "decoded programs   50 (1 instructions)"; exit 0; fi
if [ "$1" = "translate" ] && [ "$2" = "--verbose" ] && [ $# -eq 3 ]; then
  mkdir -p "$LARP_CACHE_DIR/pipelines"; i=0
  while [ $i -lt 50 ]; do echo "0x$i ps: translated"; : > "$LARP_CACHE_DIR/pipelines/$i"; i=$((i+1)); done; exit 0
fi
echo "error: unexpected argument found"; exit 2
`)
	stdin = bufio.NewReader(strings.NewReader("y\n"))
	if err := p.prebuild(); err != nil {
		t.Fatal(err)
	}
	st := LoadState(p.state)
	if !strings.Contains(st.Prebuilt, "+50 files") {
		t.Fatalf("state %q", st.Prebuilt)
	}
	b, _ := os.ReadFile(filepath.Join(p.logs, "prebuild.log"))
	if strings.Count(string(b), "> KRD.exe translate") != 5 {
		t.Fatalf("forms tried:\n%s", b)
	}
}

func TestPrebuildNothingTaken(t *testing.T) {
	p := setupFake(t, `#!/bin/sh
if [ "$1" = "shader-info" ]; then echo "decoded programs   50 (1 instructions)"; exit 0; fi
if [ "$2" = "--help" ]; then echo "Usage: larp translate [OPTIONS] <PATHS>..."; exit 0; fi
echo "error: something larp says"; exit 1
`)
	stdin = bufio.NewReader(strings.NewReader("y\n"))
	if err := p.prebuild(); err != nil {
		t.Fatal(err)
	}
	if st := LoadState(p.state); !strings.Contains(st.Prebuilt, "did not run") {
		t.Fatalf("state %q", st.Prebuilt)
	}
	b, _ := os.ReadFile(filepath.Join(p.logs, "prebuild.log"))
	if !strings.Contains(string(b), "Usage: larp translate") || strings.Count(string(b), "> KRD.exe translate") != 7 {
		t.Fatalf("log:\n%s", b)
	}
}
