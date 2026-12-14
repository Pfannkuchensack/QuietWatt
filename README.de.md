**Deutsch** | [English](README.md)

# QuietWatt

![Tray-Icon und Overlay](docs/screenshot.png)

Zeigt die Leistung eines **be quiet! Dark Power Pro 14 IO** (USB `373F:0024`) als Zahl im
Infobereich der Taskleiste und optional als kleines Always-on-Top-Overlay.

- Tray-Icon: aktuelle Watt als Zahl, Tooltip mit Eingang/Ausgang/Wirkungsgrad, Netzspannung,
  Temperatur, Lüfterdrehzahl
- Rechtsklick: Eingangs- oder Ausgangsleistung, Overlay an/aus, Overlay fixieren
  (durchklickbar), Autostart
- Doppelklick aufs Tray-Icon: Overlay an/aus; Overlay per Maus verschieben (Position wird gemerkt)
- Einstellungen und Log: `%APPDATA%\QuietWatt\`

QuietWatt ist ein inoffizielles Tool und steht in keiner Verbindung zu be quiet!.

## Download

`QuietWatt.exe` aus dem [neuesten Release](https://github.com/Pfannkuchensack/QuietWatt/releases/latest)
herunterladen und starten, eine Installation ist nicht nötig. Die Datei ist nicht signiert, daher
kann Windows SmartScreen beim ersten Start warnen („Weitere Informationen“ → „Trotzdem ausführen“).

## Bauen

Benötigt Go 1.27 oder neuer.

```
go build -ldflags "-H windowsgui -s -w" -o QuietWatt.exe .
```

Reines Go ohne cgo. `go run ./cmd/psuprobe` gibt den Rohverkehr dekodiert aus
(ohne `-active` wird nur mitgelesen).

## Zusammenspiel mit IO Center

Das Netzteil erlaubt nur **eine aktive Session**. Das Programm entscheidet selbst:

| Lage | Verhalten |
|---|---|
| `IO_Center.exe` läuft | nur mitlesen, nichts senden, auch wenn IO Center keine Werte liefert |
| IO Center läuft nicht und kein anderer Client sendet | eigene Session (Keepalive alle 0,8 s) |
| IO Center startet, während die eigene Session läuft | Session sofort abgeben; IO Center wird nach ≤ 2 s aktiv |
| Session lebt, aber keine Sensor-Updates (> 3 s) | Gerät und Session neu öffnen |

Es werden nur Lesebefehle gesendet. Befehle der Einstellungsgruppe `0x31` (Rail-/Lüftermodus)
verweigert der Encoder grundsätzlich.

## Protokoll (per USB-Mitschnitt von IO Center 1.4.1 ermittelt)

64-Byte-HID-Reports, ohne Report-ID:

```
[0] Länge n  [1] 0  [2] SID  [3] 0  [4] Seq  [5] Gruppe  [6] Befehl  [7..n] Daten  [62..63] CRC
CRC-16/MODBUS über Byte 0..61, little endian
```

| Befehl | Anfrage | Antwort |
|---|---|---|
| `01 01` Session öffnen | Nonce(4) `01` | Nonce(4) SID Status(1=aktiv) Timeout(s) |
| `01 03` Keepalive | – | Echo |
| `30 01` Sensormaske | – | `17` Maske(u16) `00` → Sensoren 0..12 |
| `30 02` Deskriptor | id | Einheit Typ Exponent |
| `30 03` Wert | id | Rohwert (LE) |
| `30 02` Notification (SID 0, Seq 0) | – | alle 0,5 s: `[id][Rohwert]…` nur geänderte Werte |

Sensoren (Wert = Rohwert × 10^Exponent):

| ID | Bedeutung | Einheit |
|---|---|---|
| 0 / 1 | Laufzeit seit Einschalten / gesamt | s |
| 2 | Lüfter | rpm |
| 3 | Temperatur | °C |
| 4 | unbekannt (Einheit `03`, bisher immer 0) | – |
| 5 | Eingangsleistung | W ×0,1 |
| 6 | Netzspannung | V ×0,01 |
| 7 / 8 | 3,3-V-Schiene Strom / Spannung | A / V ×0,01 |
| 9 / 10 | 5-V-Schiene Strom / Spannung | A / V ×0,01 |
| 11 / 12 | 12-V-Schiene Strom / Spannung | A / V ×0,01 |

Die Ausgangsleistung ist Σ U·I der drei Schienen.
