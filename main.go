// QuietWatt zeigt die Leistungsaufnahme eines be quiet! Dark Power Pro 14 IO
// im Infobereich der Taskleiste und optional als Overlay an.
package main

import (
	"log"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"github.com/Pfannkuchensack/QuietWatt/internal/config"
	"github.com/Pfannkuchensack/QuietWatt/internal/ui"
)

// version wird beim Release-Build per -ldflags "-X main.version=…" gesetzt.
var version = "dev"

func main() {
	// Nur eine Instanz.
	if _, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(`Local\QuietWatt`)); err == windows.ERROR_ALREADY_EXISTS {
		return
	}

	dir := config.Dir()
	logger := log.New(os.Stderr, "", log.LstdFlags)
	if f, err := os.Create(filepath.Join(dir, "quietwatt.log")); err == nil {
		defer f.Close()
		logger.SetOutput(f)
	}

	logger.Printf("QuietWatt %s", version)
	ui.Version = version
	ui.MigrateAutostart()
	if err := ui.Run(config.Load(), logger); err != nil {
		logger.Print(err)
		os.Exit(1)
	}
}
