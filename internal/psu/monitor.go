package psu

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"time"
)

// Mode beschreibt, wie der Monitor gerade an die Daten kommt.
type Mode int

const (
	ModeSearching Mode = iota // kein Gerät / keine Daten
	ModePassive               // IO Center hält die Session, es wird nur mitgelesen
	ModeActive                // eigene Session
)

func (m Mode) String() string {
	switch m {
	case ModePassive:
		return "über IO Center"
	case ModeActive:
		return "eigene Session"
	}
	return "suche Netzteil"
}

// Snapshot ist der aktuelle Stand aller bekannten Sensorwerte.
type Snapshot struct {
	Mode    Mode
	Values  map[uint8]float64
	Updated time.Time
	Err     error
}

func (s Snapshot) value(id uint8) (float64, bool) {
	v, ok := s.Values[id]
	return v, ok
}

// InputPower ist die vom Netzteil gemessene Eingangsleistung (Wandseite).
func (s Snapshot) InputPower() (float64, bool) { return s.value(SensorInputPower) }

var rails = []struct {
	volt, current uint8
	nominal       float64
}{
	{SensorVolt3V3, SensorCurrent3V3, 3.3},
	{SensorVolt5V, SensorCurrent5V, 5},
	{SensorVolt12V, SensorCurrent12V, 12},
}

// OutputPower ist die Summe U·I der drei Ausgangsschienen. Spannungen kommen
// im passiven Modus nur bei Änderung; bis dahin gilt die Nennspannung.
func (s Snapshot) OutputPower() (float64, bool) {
	var sum float64
	for _, r := range rails {
		i, ok := s.value(r.current)
		if !ok {
			return 0, false
		}
		u, ok := s.value(r.volt)
		if !ok {
			u = r.nominal
		}
		sum += u * i
	}
	return sum, true
}

// Fresh meldet, ob die Werte jünger als maxAge sind.
func (s Snapshot) Fresh(maxAge time.Duration) bool {
	return s.Mode != ModeSearching && !s.Updated.IsZero() && time.Since(s.Updated) < maxAge
}

func (s Snapshot) Value(id uint8) (float64, bool) { return s.value(id) }

// Monitor hält die Verbindung zum Netzteil und meldet jede Änderung.
type Monitor struct {
	OnUpdate func(Snapshot)
	Log      *log.Logger

	mode    Mode
	values  map[uint8]float64
	updated time.Time
	descs   map[uint8]SensorDesc
	foreign bool // Verkehr eines anderen Clients gesehen
}

const (
	listenWindow      = 1500 * time.Millisecond // so lange auf fremden Verkehr lauschen
	passiveSilence    = 3 * time.Second         // ohne Notifications -> neu entscheiden
	keepaliveInterval = 800 * time.Millisecond  // Session-Timeout des Geräts ist 2 s
	requestTimeout    = 500 * time.Millisecond
	stallTimeout      = 3 * time.Second
	clientCheck       = 2 * time.Second // so oft im aktiven Modus nach IO Center sehen
)

// otherClientRunning meldet, ob ein anderer Client (IO Center) läuft. Solange
// er läuft, wird keine eigene Session geöffnet. Variable für Tests.
var otherClientRunning = ioCenterRunning

func (m *Monitor) logf(format string, args ...any) {
	if m.Log != nil {
		m.Log.Printf(format, args...)
	}
}

func (m *Monitor) emit(err error) {
	if m.OnUpdate != nil {
		m.OnUpdate(Snapshot{Mode: m.mode, Values: maps.Clone(m.values), Updated: m.updated, Err: err})
	}
}

// Run läuft, bis ctx beendet wird, und verbindet sich bei Fehlern neu.
func (m *Monitor) Run(ctx context.Context) {
	for ctx.Err() == nil {
		m.mode, m.values, m.updated = ModeSearching, map[uint8]float64{}, time.Time{}
		m.descs = maps.Clone(DefaultSensors)
		path, err := FindDevice()
		if err == nil {
			var dev *Device
			if dev, err = Open(path); err == nil {
				m.logf("Gerät geöffnet: %s", path)
				err = m.serve(ctx, dev)
				dev.Close()
			}
		}
		if ctx.Err() != nil {
			return
		}
		m.logf("Verbindung: %v", err)
		if errors.Is(err, errStalled) {
			sleep(ctx, 500*time.Millisecond) // Werte noch kurz stehen lassen, gleich neu verbinden
			continue
		}
		m.mode = ModeSearching
		m.emit(err)
		sleep(ctx, 3*time.Second)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// handle verarbeitet einen Frame, der keine Antwort auf eigene Anfragen ist.
// Sensor-Updates werden übernommen, Verkehr anderer Clients in m.foreign vermerkt.
func (m *Monitor) handle(f Frame, ownSID uint8) {
	if f.SID == 0 && f.Seq == 0 && f.Cmd == CmdSensorDesc {
		changed := false
		err := ParseSensorUpdate(f.Payload, m.descs, func(id uint8, v float64) {
			m.values[id] = v
			changed = true
		})
		if err != nil {
			m.logf("Notification: %v (%v)", err, f)
		}
		if changed {
			m.updated = time.Now()
			m.emit(nil)
		}
		return
	}
	// Session-Statusmeldungen (Seq 0) können vor der Antwort auf das eigene
	// Öffnen eintreffen; sie zählen nur, wenn die eigene Session inaktiv wird.
	if f.Seq == 0 && f.Cmd == CmdSessionOpen {
		if ownSID != 0 && f.SID == ownSID && len(f.Payload) > 0 && f.Payload[0] == 0 {
			m.logf("eigene Session %d inaktiv", ownSID)
			m.foreign = true
		}
		return
	}
	// Antworten an eine fremde Session oder ein fremder Session-Aufbau.
	if f.Seq != 0 && ((f.SID != 0 && f.SID != ownSID) || (f.SID == 0 && f.Cmd == CmdSessionOpen)) {
		if !m.foreign {
			m.logf("anderer Client erkannt: %v", f)
		}
		m.foreign = true
	}
}

func (m *Monitor) read(dev *Device, timeout time.Duration) (*Frame, error) {
	b, err := dev.Read(timeout)
	if err != nil || b == nil {
		return nil, err
	}
	f, err := Decode(b)
	if err != nil {
		m.logf("verworfen: %v", err)
		return nil, nil
	}
	return &f, nil
}

// serve entscheidet zwischen Mitlesen und eigener Session. Das Netzteil
// erlaubt nur eine aktive Session; eine zweite (z. B. IO Center) bekommt
// "Inactive" und meldet "ReplugRequired", bis die erste abgelaufen ist.
func (m *Monitor) serve(ctx context.Context, dev *Device) error {
	for ctx.Err() == nil {
		// Erst lauschen: Ist schon ein anderer Client aktiv, nur mitlesen.
		m.foreign = false
		start := time.Now()
		for time.Since(start) < listenWindow && !m.foreign {
			f, err := m.read(dev, 200*time.Millisecond)
			if err != nil {
				return err
			}
			if f != nil {
				m.handle(*f, 0)
			}
		}
		if m.foreign || m.updated.After(start) || otherClientRunning() {
			if err := m.passive(ctx, dev); err != nil {
				return err
			}
			continue
		}
		err := m.active(ctx, dev)
		if errors.Is(err, errYield) {
			m.logf("gebe Session an den anderen Client ab")
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (m *Monitor) passive(ctx context.Context, dev *Device) error {
	m.logf("Modus: passiv (anderer Client aktiv)")
	m.mode = ModePassive
	m.emit(nil)
	entered := time.Now()
	waiting := false // IO Center läuft, liefert aber keine Daten
	for ctx.Err() == nil {
		f, err := m.read(dev, 500*time.Millisecond)
		if err != nil {
			return err
		}
		if f != nil {
			m.handle(*f, 0)
		}
		last := m.updated
		if last.Before(entered) {
			last = entered
		}
		if time.Since(last) <= passiveSilence {
			if waiting {
				m.logf("IO Center liefert wieder Daten")
				waiting = false
			}
			continue
		}
		// Läuft IO Center noch, gehört die Session ihm: weiter mitlesen statt
		// eine eigene Session zu öffnen, die seine stören würde.
		if !otherClientRunning() {
			m.logf("keine Daten mehr im passiven Modus")
			return nil
		}
		if !waiting {
			m.logf("keine Daten, IO Center läuft: lese weiter mit")
			waiting = true
			m.emit(errOtherClientSilent)
		}
	}
	return nil
}

type session struct {
	m   *Monitor
	dev *Device
	sid uint8
	seq uint8
}

var (
	errTimeout = errors.New("psu: keine Antwort")
	errStalled = errors.New("psu: keine Sensor-Updates mehr, verbinde neu")
	errYield   = errors.New("psu: anderer Client möchte die Session")

	errOtherClientSilent = errors.New("IO Center läuft, liefert aber keine Werte")
)

// request sendet eine Anfrage und wartet auf die Antwort mit gleicher Sequenznummer.
// Notifications, die dazwischen eintreffen, werden normal verarbeitet.
func (s *session) request(cmd uint16, payload ...byte) (Frame, error) {
	if s.m.foreign {
		return Frame{}, errYield
	}
	s.seq++
	if s.seq == 0 {
		s.seq = 1 // 0 ist für Notifications reserviert
	}
	req := Frame{SID: s.sid, Seq: s.seq, Cmd: cmd, Payload: payload}
	b, err := req.Encode()
	if err != nil {
		return Frame{}, err
	}
	if err := s.dev.Write(b); err != nil {
		return Frame{}, err
	}
	for end := time.Now().Add(requestTimeout); time.Now().Before(end); {
		f, err := s.m.read(s.dev, requestTimeout)
		if err != nil {
			return Frame{}, err
		}
		if f == nil {
			continue
		}
		if f.Seq == req.Seq && f.Cmd == cmd && f.SID == s.sid {
			return *f, nil
		}
		s.m.handle(*f, s.sid)
	}
	return Frame{}, fmt.Errorf("%w auf %04x", errTimeout, cmd)
}

func (m *Monitor) active(ctx context.Context, dev *Device) error {
	s := &session{m: m, dev: dev, seq: 1}
	nonce := []byte{0x54, 0x4e, 0x00, 0x00} // "NT"
	open, err := s.request(CmdSessionOpen, append(nonce, 0x01)...)
	if err != nil {
		return err
	}
	// Antwort: Nonce(4) SID(1) Status(1: aktiv, 0: inaktiv) Timeout(1, Sekunden)
	if len(open.Payload) < 6 || string(open.Payload[:4]) != string(nonce) || open.Payload[4] == 0 {
		return fmt.Errorf("psu: unerwartete Session-Antwort %v", open)
	}
	s.sid = open.Payload[4]
	if open.Payload[5] == 0 {
		// Ein anderer Client hält die aktive Session; unsere läuft von selbst ab.
		m.logf("Session %d inaktiv, anderer Client aktiv", s.sid)
		return errYield
	}
	m.logf("Modus: aktiv, Session %d", s.sid)
	m.mode = ModeActive

	// Deskriptoren und Startwerte lesen.
	mask, err := s.request(CmdSensorMask)
	if err != nil {
		return err
	}
	if len(mask.Payload) < 3 {
		return fmt.Errorf("psu: Sensormaske %v", mask)
	}
	bits := uint16(mask.Payload[1]) | uint16(mask.Payload[2])<<8
	for id := range uint8(maxSensors) {
		if bits&(1<<id) == 0 {
			continue
		}
		d, err := s.request(CmdSensorDesc, id)
		if err != nil {
			return err
		}
		if len(d.Payload) >= 3 {
			m.descs[id] = SensorDesc{Unit: Unit(d.Payload[0]), Type: d.Payload[1], Exp: int8(d.Payload[2])}
		}
		v, err := s.request(CmdSensorValue, id)
		if err != nil {
			return err
		}
		if len(v.Payload) > 0 {
			m.values[id] = m.descs[id].Value(v.Payload)
		}
	}
	m.updated = time.Now()
	m.emit(nil)

	lastKA, lastCheck := time.Now(), time.Now()
	for ctx.Err() == nil {
		// Ein anderer Client (IO Center) will das Gerät: keine Keepalives mehr
		// senden, dann läuft unsere Session nach 2 s ab und seine wird aktiv.
		if m.foreign {
			return errYield
		}
		if time.Since(lastCheck) >= clientCheck {
			lastCheck = time.Now()
			if otherClientRunning() {
				m.logf("IO Center gestartet")
				return errYield
			}
		}
		// Watchdog: Das Gerät sendet sonst alle 0,5 s Updates. Bleiben sie aus,
		// obwohl die Session lebt, wird komplett neu verbunden.
		if time.Since(m.updated) > stallTimeout {
			return errStalled
		}
		if time.Since(lastKA) >= keepaliveInterval {
			lastKA = time.Now()
			if _, err := s.request(CmdKeepalive); err != nil {
				return err
			}
			continue
		}
		f, err := m.read(dev, time.Until(lastKA.Add(keepaliveInterval)))
		if err != nil {
			return err
		}
		if f != nil {
			m.handle(*f, s.sid)
		}
	}
	return nil
}
