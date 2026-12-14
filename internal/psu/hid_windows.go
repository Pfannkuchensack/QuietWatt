package psu

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var guidHID = windows.GUID{Data1: 0x4d1e55b2, Data2: 0xf16f, Data3: 0x11cf, Data4: [8]byte{0x88, 0xcb, 0x00, 0x11, 0x11, 0x00, 0x00, 0x30}}

var ErrNotFound = errors.New("psu: Netzteil nicht gefunden")

// Device ist ein geöffnetes HID-Gerät. Windows liefert jeden Input-Report an
// alle offenen Handles, daher kann parallel zu IO Center gelesen werden.
//
// Overlapped-Strukturen und Puffer liegen im Device (Heap), nicht auf dem
// Stack: Der Kernel schreibt beim Abschluss einer asynchronen Operation an
// deren Adresse, Go darf einen Goroutine-Stack aber jederzeit verschieben.
// Read darf nur von einer Goroutine gleichzeitig aufgerufen werden.
type Device struct {
	h       windows.Handle
	path    string
	writeMu sync.Mutex
	wev     windows.Handle
	rev     windows.Handle
	rov     windows.Overlapped
	wov     windows.Overlapped
	rbuf    [ReportSize + 1]byte
	wbuf    [ReportSize + 1]byte
	closeMu sync.Once
}

// FindDevice liefert den Interface-Pfad des ersten passenden Netzteils.
func FindDevice() (string, error) {
	paths, err := windows.CM_Get_Device_Interface_List("", &guidHID, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	if err != nil {
		return "", err
	}
	needle := fmt.Sprintf("vid_%04x&pid_%04x", VendorID, ProductID)
	for _, p := range paths {
		if strings.Contains(strings.ToLower(p), needle) {
			return p, nil
		}
	}
	return "", ErrNotFound
}

// Open öffnet das Gerät geteilt (IO Center darf es weiter benutzen).
func Open(path string) (*Device, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, fmt.Errorf("psu: öffnen: %w", err)
	}
	d := &Device{h: h, path: path}
	if d.rev, err = windows.CreateEvent(nil, 1, 0, nil); err == nil {
		d.wev, err = windows.CreateEvent(nil, 1, 0, nil)
	}
	if err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *Device) Path() string { return d.path }

// Read wartet bis zu timeout auf den nächsten Report (64 Byte ohne Report-ID).
// Bei Zeitüberschreitung ist das Ergebnis nil ohne Fehler.
func (d *Device) Read(timeout time.Duration) ([]byte, error) {
	timeout = max(timeout, time.Millisecond)
	buf, ov := d.rbuf[:], &d.rov
	*ov = windows.Overlapped{HEvent: d.rev}
	var n uint32
	err := windows.ReadFile(d.h, buf, &n, ov)
	if err == windows.ERROR_IO_PENDING {
		ev, werr := windows.WaitForSingleObject(d.rev, uint32(timeout.Milliseconds()))
		if werr != nil {
			windows.CancelIoEx(d.h, ov)
			windows.GetOverlappedResult(d.h, ov, &n, true)
			return nil, werr
		}
		if ev == uint32(windows.WAIT_TIMEOUT) {
			windows.CancelIoEx(d.h, ov)
			// Abbruch abwarten; ein inzwischen fertiger Report wird trotzdem geliefert.
			if windows.GetOverlappedResult(d.h, ov, &n, true) != nil {
				return nil, nil
			}
		} else {
			err = windows.GetOverlappedResult(d.h, ov, &n, true)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("psu: lesen: %w", err)
	}
	if n < ReportSize+1 {
		return nil, fmt.Errorf("psu: kurzer Report (%d Byte)", n)
	}
	// Kopie, denn rbuf wird beim nächsten Read überschrieben.
	return append([]byte(nil), buf[1:ReportSize+1]...), nil
}

// Write sendet einen 64-Byte-Report (Report-ID 0 wird vorangestellt).
func (d *Device) Write(report []byte) error {
	if len(report) != ReportSize {
		return ErrLength
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	buf, ov := d.wbuf[:], &d.wov
	buf[0] = 0
	copy(buf[1:], report)
	*ov = windows.Overlapped{HEvent: d.wev}
	var n uint32
	err := windows.WriteFile(d.h, buf, &n, ov)
	if err == windows.ERROR_IO_PENDING {
		ev, werr := windows.WaitForSingleObject(d.wev, 1000)
		if werr != nil || ev == uint32(windows.WAIT_TIMEOUT) {
			windows.CancelIoEx(d.h, ov)
			windows.GetOverlappedResult(d.h, ov, &n, true)
			if werr != nil {
				return werr
			}
			return errors.New("psu: schreiben: Zeitüberschreitung")
		}
		err = windows.GetOverlappedResult(d.h, ov, &n, true)
	}
	if err != nil {
		return fmt.Errorf("psu: schreiben: %w", err)
	}
	return nil
}

func (d *Device) Close() error {
	d.closeMu.Do(func() {
		windows.CancelIoEx(d.h, nil)
		windows.CloseHandle(d.h)
		if d.rev != 0 {
			windows.CloseHandle(d.rev)
		}
		if d.wev != 0 {
			windows.CloseHandle(d.wev)
		}
	})
	return nil
}
