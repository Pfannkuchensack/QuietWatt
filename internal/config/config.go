// Package config speichert die Einstellungen unter %APPDATA%\QuietWatt.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Config struct {
	Overlay    bool  `json:"overlay"`    // Overlay-Fenster anzeigen
	Locked     bool  `json:"locked"`     // Overlay fixiert und durchklickbar
	ShowOutput bool  `json:"showOutput"` // Hauptwert: Ausgangs- statt Eingangsleistung
	Opacity    uint8 `json:"opacity"`    // Deckkraft des Overlay-Hintergrunds
	HasPos     bool  `json:"hasPos"`
	X          int32 `json:"x"`
	Y          int32 `json:"y"`
	path       string
}

// Dir liefert das Datenverzeichnis und legt es bei Bedarf an.
func Dir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	d := filepath.Join(base, "QuietWatt")
	if _, err := os.Stat(d); os.IsNotExist(err) {
		// Einstellungen vom früheren Namen "NetzteilOverlay" übernehmen.
		os.Rename(filepath.Join(base, "NetzteilOverlay"), d)
	}
	os.MkdirAll(d, 0o755)
	return d
}

func Load() *Config {
	c := &Config{Overlay: true, Opacity: 170, path: filepath.Join(Dir(), "config.json")}
	if b, err := os.ReadFile(c.path); err == nil {
		json.Unmarshal(b, c)
	}
	return c
}

func (c *Config) Save() error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}
