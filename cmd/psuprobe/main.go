// psuprobe gibt die Reports des Netzteils dekodiert aus. Ohne -active wird
// ausschließlich gelesen (nichts an das Gerät gesendet).
package main

import (
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/Pfannkuchensack/QuietWatt/internal/psu"
)

func main() {
	active := flag.Bool("active", false, "eigene Session öffnen und Sensoren abfragen")
	dur := flag.Duration("t", 6*time.Second, "Laufzeit")
	flag.Parse()

	path, err := psu.FindDevice()
	if err != nil {
		log.Fatal(err)
	}
	dev, err := psu.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer dev.Close()
	fmt.Println("Gerät:", path)

	start := time.Now()
	stamp := func() string { return fmt.Sprintf("%6.3f", time.Since(start).Seconds()) }
	send := func(f psu.Frame) {
		b, err := f.Encode()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(stamp(), ">>", f)
		if err := dev.Write(b); err != nil {
			log.Fatal(err)
		}
	}

	var seq uint8 = 1
	var sid uint8
	next := func() uint8 { seq++; return seq }
	if *active {
		send(psu.Frame{Seq: next(), Cmd: psu.CmdSessionOpen, Payload: []byte{0x34, 0x12, 0, 0, 1}})
	}
	queried := false
	lastKA := time.Now()
	for time.Since(start) < *dur {
		b, err := dev.Read(200 * time.Millisecond)
		if err != nil {
			log.Fatal(err)
		}
		if b != nil {
			f, err := psu.Decode(b)
			if err != nil {
				fmt.Println(stamp(), "<<", err, fmt.Sprintf("%x", b))
				continue
			}
			fmt.Println(stamp(), "<<", f)
			if f.SID == 0 && f.Seq == 0 && f.Cmd == psu.CmdSensorDesc {
				psu.ParseSensorUpdate(f.Payload, psu.DefaultSensors, func(id uint8, v float64) {
					fmt.Printf("         sensor %2d = %g %s\n", id, v, psu.DefaultSensors[id].Unit)
				})
			}
			if *active && sid == 0 && f.Cmd == psu.CmdSessionOpen && f.SID != 0 && f.Seq == 0 {
				sid = f.SID
				fmt.Println("         -> Session", sid)
			}
		}
		if *active && sid != 0 {
			if !queried {
				queried = true
				send(psu.Frame{SID: sid, Seq: next(), Cmd: psu.CmdSensorMask})
				send(psu.Frame{SID: sid, Seq: next(), Cmd: psu.CmdSensorValue, Payload: []byte{psu.SensorInputPower}})
			}
			if time.Since(lastKA) > 800*time.Millisecond {
				lastKA = time.Now()
				send(psu.Frame{SID: sid, Seq: next(), Cmd: psu.CmdKeepalive})
			}
		}
	}
}
