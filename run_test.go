//go:build !windows

package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestRunTranslate(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	exe := filepath.Join(dir, "bin", "larp.exe")
	os.WriteFile(exe, []byte("#!/bin/sh\nif [ \"$2\" = \"--pipelines\" ] && [ \"$4\" = \"--jobs\" ]; then echo \"error: unexpected argument '--jobs' found\"; echo 'Usage: larp translate'; exit 2; fi\ni=0; while [ $i -lt 3000 ]; do echo \"0x$i ps: translated\"; i=$((i+1)); done; echo '0xff cs: does not translate'\n"), 0o755)
	p := newPaths(dir)
	var lines, ok, bad, ticks int
	count := func(l string) {
		lines++
		switch LineOutcome(l) {
		case 1:
			ok++
		case -1:
			bad++
		}
	}
	code, usage := p.runTranslate([]string{"translate", "--pipelines", "--verbose", "--jobs", "4", "x"}, os.Environ(), io.Discard, func(string) {}, func() { ticks++ })
	if code != 2 || !usage {
		t.Fatalf("first form: code %d usage %v", code, usage)
	}
	code, usage = p.runTranslate([]string{"translate", "--pipelines", "--verbose", "x"}, os.Environ(), io.Discard, count, func() { ticks++ })
	if code != 0 || usage || lines != 3001 || ok != 3000 || bad != 1 || ticks == 0 {
		t.Fatalf("second form: code %d usage %v lines %d ok %d bad %d ticks %d", code, usage, lines, ok, bad, ticks)
	}
}
