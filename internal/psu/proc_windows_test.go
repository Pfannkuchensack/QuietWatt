package psu

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProcessRunning(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !processRunning(strings.ToUpper(filepath.Base(self))) {
		t.Errorf("eigener Prozess %s nicht gefunden", filepath.Base(self))
	}
	if processRunning("gibt-es-nicht-4711.exe") {
		t.Error("nicht vorhandener Prozess gemeldet")
	}
}
