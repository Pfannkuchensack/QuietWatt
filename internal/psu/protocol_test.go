package psu

import (
	"encoding/hex"
	"testing"
)

// report baut aus "Nutzbytes | CRC" (Format des Mitschnitts) einen 64-Byte-Report.
func report(t *testing.T, data, crc string) []byte {
	t.Helper()
	b := make([]byte, ReportSize)
	d, _ := hex.DecodeString(data)
	c, _ := hex.DecodeString(crc)
	copy(b, d)
	copy(b[crcOffset:], c)
	return b
}

func TestEncodeMatchesCapture(t *testing.T) {
	cases := []struct {
		f         Frame
		data, crc string
	}{
		{Frame{SID: 0, Seq: 2, Cmd: CmdSessionOpen, Payload: []byte{0x34, 0x12, 0, 0, 1}}, "0b0000000201013412000001", "5eef"},
		{Frame{SID: 1, Seq: 0x2b, Cmd: CmdKeepalive}, "060001002b0103", "4aa2"},
		{Frame{SID: 1, Seq: 0x0a, Cmd: CmdSensorDesc, Payload: []byte{0}}, "070001000a300200", "eadb"},
		{Frame{SID: 1, Seq: 0x23, Cmd: CmdSensorValue, Payload: []byte{0x0c}}, "070001002330030c", "93c7"},
	}
	for _, c := range cases {
		got, err := c.f.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if want := report(t, c.data, c.crc); string(got) != string(want) {
			t.Errorf("%v:\n got %x\nwant %x", c.f, got, want)
		}
	}
}

func TestRefuseSettings(t *testing.T) {
	if _, err := (Frame{SID: 1, Cmd: 0x3104, Payload: []byte{0, 1}}).Encode(); err == nil {
		t.Fatal("Einstellungsbefehl wurde kodiert")
	}
}

func TestDecodeNotification(t *testing.T) {
	f, err := Decode(report(t, "1d00000000300202540103380576110707010955040af8010b790b0cb004", "6919"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Cmd != CmdSensorDesc || f.SID != 0 || f.Seq != 0 {
		t.Fatalf("Header falsch: %v", f)
	}
	got := map[uint8]float64{}
	if err := ParseSensorUpdate(f.Payload, DefaultSensors, func(id uint8, v float64) { got[id] = v }); err != nil {
		t.Fatal(err)
	}
	want := map[uint8]float64{2: 340, 3: 56, 5: 447.0, 7: 2.63, 9: 11.09, 10: 5.04, 11: 29.37, 12: 12.00}
	for id, w := range want {
		if d := got[id] - w; d > 1e-9 || d < -1e-9 {
			t.Errorf("Sensor %d = %v, erwartet %v", id, got[id], w)
		}
	}
}

func TestDecodeBadCRC(t *testing.T) {
	if _, err := Decode(report(t, "060001002b0103", "0000")); err != ErrCRC {
		t.Fatalf("err = %v", err)
	}
}
