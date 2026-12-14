**English** | [Deutsch](README.de.md)

# QuietWatt

![Tray icon and overlay](docs/screenshot.png)

Shows the power draw of a **be quiet! Dark Power Pro 14 IO** (USB `373F:0024`) as a number in
the Windows notification area and, optionally, as a small always-on-top overlay.

- Tray icon: current watts as a number; tooltip with input/output/efficiency, mains voltage,
  temperature and fan speed
- Right-click: show input or output power, toggle the overlay, lock the overlay
  (click-through), start with Windows
- Double-click the tray icon to toggle the overlay; drag the overlay with the mouse (its position
  is remembered)
- Settings and log: `%APPDATA%\QuietWatt\`

The UI is in German. QuietWatt is an unofficial tool and not affiliated with be quiet!.

## Download

Grab `QuietWatt.exe` from the [latest release](https://github.com/Pfannkuchensack/QuietWatt/releases/latest)
and run it; no installation needed. The binary is not code-signed, so Windows SmartScreen may
warn on first start ("More info" → "Run anyway").

## Building

Requires Go 1.27 or newer.

```
go build -ldflags "-H windowsgui -s -w" -o QuietWatt.exe .
```

Pure Go, no cgo. `go run ./cmd/psuprobe` prints the raw traffic decoded
(without `-active` it only listens).

## Coexistence with IO Center

The PSU allows only **one active session**. The program decides on its own:

| Situation | Behavior |
|---|---|
| `IO_Center.exe` is running | listen only, send nothing, even while IO Center delivers no values |
| IO Center is not running and no other client is sending | own session (keepalive every 0.8 s) |
| IO Center starts while the own session is active | give up the session immediately; IO Center becomes active within ≤ 2 s |
| Session alive, but no sensor updates (> 3 s) | reopen device and session |

Only read commands are sent. The encoder always refuses commands from the settings group
`0x31` (rail/fan mode).

## Protocol (reverse-engineered from a USB capture of IO Center 1.4.1)

64-byte HID reports, no report ID:

```
[0] length n  [1] 0  [2] SID  [3] 0  [4] seq  [5] group  [6] command  [7..n] data  [62..63] CRC
CRC-16/MODBUS over bytes 0..61, little endian
```

| Command | Request | Response |
|---|---|---|
| `01 01` open session | nonce(4) `01` | nonce(4) SID status(1=active) timeout(s) |
| `01 03` keepalive | – | echo |
| `30 01` sensor mask | – | `17` mask(u16) `00` → sensors 0..12 |
| `30 02` descriptor | id | unit type exponent |
| `30 03` value | id | raw value (LE) |
| `30 02` notification (SID 0, seq 0) | – | every 0.5 s: `[id][raw value]…`, changed values only |

Sensors (value = raw × 10^exponent):

| ID | Meaning | Unit |
|---|---|---|
| 0 / 1 | uptime since power-on / total runtime | s |
| 2 | fan | rpm |
| 3 | temperature | °C |
| 4 | unknown (unit `03`, always 0 so far) | – |
| 5 | input power | W ×0.1 |
| 6 | mains voltage | V ×0.01 |
| 7 / 8 | 3.3 V rail current / voltage | A / V ×0.01 |
| 9 / 10 | 5 V rail current / voltage | A / V ×0.01 |
| 11 / 12 | 12 V rail current / voltage | A / V ×0.01 |

Output power is Σ V·I over the three rails.
