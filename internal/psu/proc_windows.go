package psu

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ioCenterExe ist die IO-Center-Oberfläche. Der Dienst
// bequietIOCenterService greift nicht auf das Netzteil zu.
const ioCenterExe = "io_center.exe"

// ioCenterRunning meldet, ob IO Center läuft. Öffnet QuietWatt dann eine
// eigene Session (etwa in einer Pause von IO Center), vergibt das Netzteil
// dieselbe SID 1 ein zweites Mal; IO Center bekommt fremde Antworten und
// erholt sich davon erst nach einem Neustart.
func ioCenterRunning() bool { return processRunning(ioCenterExe) }

// processRunning meldet, ob ein Prozess mit diesem Dateinamen läuft.
func processRunning(exe string) bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	pe := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), exe) {
			return true
		}
	}
	return false
}
