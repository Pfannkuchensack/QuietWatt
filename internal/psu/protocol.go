// Package psu spricht das QLink-HID-Protokoll der be quiet! Dark Power Pro 14 IO
// Netzteile. Das Protokoll ist per USB-Mitschnitt von IO Center 1.4.1 ermittelt.
//
// Aufbau eines 64-Byte-Reports:
//
//	[0]      Länge n (Anzahl der folgenden Nutzbytes 1..n)
//	[1]      0
//	[2]      Session-ID (0 = keine/Broadcast)
//	[3]      0
//	[4]      Sequenznummer (Antworten spiegeln sie, Notifications haben 0)
//	[5]      Befehlsgruppe
//	[6]      Befehl
//	[7..n]   Nutzdaten
//	[62..63] CRC-16/MODBUS über Byte 0..61, little endian
package psu

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	VendorID  = 0x373f
	ProductID = 0x0024

	ReportSize = 64
	crcOffset  = ReportSize - 2
	headerSize = 7 // inkl. Längenbyte
	maxPayload = crcOffset - headerSize
)

// Befehle (Gruppe<<8 | Befehl).
const (
	CmdSessionOpen   uint16 = 0x0101 // Anfrage: Nonce(4) 01 -> Nonce(4) SID Status Timeout
	CmdSessionList   uint16 = 0x0102 // Broadcast vom Gerät
	CmdKeepalive     uint16 = 0x0103
	CmdSensorMask    uint16 = 0x3001 // -> [?] [Bitmaske u16] [?]
	CmdSensorDesc    uint16 = 0x3002 // Anfrage: [id] -> [Einheit][Typ][Exponent]; als Notification: Werteliste
	CmdSensorValue   uint16 = 0x3003 // Anfrage: [id] -> Wert
	cmdGroupSettings uint8  = 0x31   // Einstellungen (Rail-/Lüftermodus) – wird bewusst nie gesendet
)

var (
	ErrCRC    = errors.New("psu: CRC stimmt nicht")
	ErrLength = errors.New("psu: ungültige Länge")
)

// Frame ist eine dekodierte Nachricht.
type Frame struct {
	SID     uint8
	Seq     uint8
	Cmd     uint16
	Payload []byte
}

func (f Frame) String() string {
	return fmt.Sprintf("sid=%d seq=%02x cmd=%04x % x", f.SID, f.Seq, f.Cmd, f.Payload)
}

// Encode baut einen 64-Byte-Report.
func (f Frame) Encode() ([]byte, error) {
	if len(f.Payload) > maxPayload {
		return nil, ErrLength
	}
	if uint8(f.Cmd>>8) == cmdGroupSettings {
		return nil, fmt.Errorf("psu: Einstellungsbefehl %04x wird nicht gesendet", f.Cmd)
	}
	b := make([]byte, ReportSize)
	b[0] = byte(headerSize - 1 + len(f.Payload))
	b[2] = f.SID
	b[4] = f.Seq
	b[5] = byte(f.Cmd >> 8)
	b[6] = byte(f.Cmd)
	copy(b[headerSize:], f.Payload)
	binary.LittleEndian.PutUint16(b[crcOffset:], crc16(b[:crcOffset]))
	return b, nil
}

// Decode prüft und zerlegt einen 64-Byte-Report.
func Decode(b []byte) (Frame, error) {
	if len(b) != ReportSize {
		return Frame{}, ErrLength
	}
	if binary.LittleEndian.Uint16(b[crcOffset:]) != crc16(b[:crcOffset]) {
		return Frame{}, ErrCRC
	}
	n := int(b[0])
	if n < headerSize-1 || n >= crcOffset {
		return Frame{}, ErrLength
	}
	return Frame{
		SID:     b[2],
		Seq:     b[4],
		Cmd:     uint16(b[5])<<8 | uint16(b[6]),
		Payload: append([]byte(nil), b[headerSize:n+1]...),
	}, nil
}

// crc16 ist CRC-16/MODBUS (Poly 0x8005 reflektiert, Init 0xFFFF).
func crc16(data []byte) uint16 {
	crc := uint16(0xffff)
	for _, v := range data {
		crc ^= uint16(v)
		for range 8 {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0xa001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

// Unit ist der Einheitencode aus dem Sensor-Deskriptor.
type Unit uint8

const (
	UnitRPM     Unit = 0x01
	UnitCelsius Unit = 0x02
	UnitPercent Unit = 0x03 // vermutet
	UnitWatt    Unit = 0x04
	UnitVolt    Unit = 0x07
	UnitAmpere  Unit = 0x08
	UnitSeconds Unit = 0x0c
)

func (u Unit) String() string {
	switch u {
	case UnitRPM:
		return "rpm"
	case UnitCelsius:
		return "°C"
	case UnitPercent:
		return "%"
	case UnitWatt:
		return "W"
	case UnitVolt:
		return "V"
	case UnitAmpere:
		return "A"
	case UnitSeconds:
		return "s"
	}
	return fmt.Sprintf("u%02x", uint8(u))
}

// SensorDesc beschreibt einen Sensor: Wert = Rohwert * 10^Exp.
type SensorDesc struct {
	Unit Unit
	Type uint8
	Exp  int8
}

// Size liefert die Länge des Rohwerts in Bytes.
func (d SensorDesc) Size() int {
	switch d.Type {
	case 0x00, 0x01:
		return 1
	case 0x02, 0x03:
		return 2
	case 0x04, 0x05, 0x06:
		return 4
	}
	return 0
}

func (d SensorDesc) signed() bool { return d.Type == 0x01 || d.Type == 0x03 || d.Type == 0x05 }

// Value rechnet einen Rohwert in die physikalische Größe um.
func (d SensorDesc) Value(raw []byte) float64 {
	var v int64
	switch len(raw) {
	case 1:
		v = int64(raw[0])
		if d.signed() {
			v = int64(int8(raw[0]))
		}
	case 2:
		u := binary.LittleEndian.Uint16(raw)
		v = int64(u)
		if d.signed() {
			v = int64(int16(u))
		}
	case 4:
		u := binary.LittleEndian.Uint32(raw)
		v = int64(u)
		if d.signed() {
			v = int64(int32(u))
		}
	case 8:
		v = int64(binary.LittleEndian.Uint64(raw))
	}
	return float64(v) * math.Pow10(int(d.Exp))
}

// Sensor-IDs der Dark Power Pro 14 IO.
const (
	SensorUptime     = 0
	SensorRuntime    = 1
	SensorFanRPM     = 2
	SensorTemp       = 3
	SensorFanDuty    = 4
	SensorInputPower = 5
	SensorInputVolt  = 6
	SensorCurrent3V3 = 7
	SensorVolt3V3    = 8
	SensorCurrent5V  = 9
	SensorVolt5V     = 10
	SensorCurrent12V = 11
	SensorVolt12V    = 12
	maxSensors       = 16
)

// DefaultSensors ist die vom Gerät gelesene Deskriptortabelle (Firmware 1.7.0).
// Sie wird im passiven Modus benutzt, in dem keine Anfragen gesendet werden.
var DefaultSensors = map[uint8]SensorDesc{
	SensorUptime:     {UnitSeconds, 0x06, 0},
	SensorRuntime:    {UnitSeconds, 0x06, 0},
	SensorFanRPM:     {UnitRPM, 0x02, 0},
	SensorTemp:       {UnitCelsius, 0x00, 0},
	SensorFanDuty:    {UnitPercent, 0x00, 0},
	SensorInputPower: {UnitWatt, 0x02, -1},
	SensorInputVolt:  {UnitVolt, 0x02, -2},
	SensorCurrent3V3: {UnitAmpere, 0x02, -2},
	SensorVolt3V3:    {UnitVolt, 0x02, -2},
	SensorCurrent5V:  {UnitAmpere, 0x02, -2},
	SensorVolt5V:     {UnitVolt, 0x02, -2},
	SensorCurrent12V: {UnitAmpere, 0x02, -2},
	SensorVolt12V:    {UnitVolt, 0x02, -2},
}

// ParseSensorUpdate zerlegt die Nutzdaten einer Sensor-Notification
// ([id][Rohwert]...) und ruft fn für jeden Eintrag auf.
func ParseSensorUpdate(payload []byte, descs map[uint8]SensorDesc, fn func(id uint8, v float64)) error {
	for i := 0; i < len(payload); {
		id := payload[i]
		d, ok := descs[id]
		size := d.Size()
		if !ok || size == 0 {
			return fmt.Errorf("psu: unbekannter Sensor %d in Notification", id)
		}
		if i+1+size > len(payload) {
			return ErrLength
		}
		fn(id, d.Value(payload[i+1:i+1+size]))
		i += 1 + size
	}
	return nil
}
