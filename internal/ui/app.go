// Package ui zeigt die Netzteilwerte als Tray-Icon und optionales Overlay.
package ui

import (
	"context"
	"fmt"
	"image/color"
	"log"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Pfannkuchensack/QuietWatt/internal/config"
	"github.com/Pfannkuchensack/QuietWatt/internal/psu"
)

const (
	wmTray   = wmApp + 1
	wmUpdate = wmApp + 2

	timerTick = 1

	idHeader = iota + 100
	idOverlay
	idLocked
	idShowInput
	idShowOutput
	idAutostart
	idVersion
	idQuit

	staleAfter = 5 * time.Second
)

type App struct {
	cfg *config.Config
	log *log.Logger

	mu      sync.Mutex
	snap    psu.Snapshot
	pending atomic.Bool

	inst           uintptr
	msgWnd         uintptr
	overlay        uintptr
	icon           uintptr
	iconText       string
	tip            string
	taskbarCreated uint32
	trayAdded      bool
	placed         bool
	ticks          int
}

var app *App // die WndProcs brauchen einen globalen Bezug

// Version wird im Menü angezeigt.
var Version = "dev"

// Run startet Monitor und Oberfläche und kehrt erst beim Beenden zurück.
func Run(cfg *config.Config, logger *log.Logger) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pSetProcessDpiAwarenessContext.Call(dpiAwareV2)

	a := &App{cfg: cfg, log: logger}
	app = a
	a.inst, _, _ = pGetModuleHandleW.Call(0)
	if err := a.createWindows(); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() {
		m := &psu.Monitor{Log: logger, OnUpdate: a.update}
		m.Run(ctx)
	})

	a.refresh()
	pSetTimer.Call(a.msgWnd, timerTick, 1000, 0)

	var m msg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	cancel()
	wg.Wait() // Monitor schließt das Gerät sauber
	a.removeTray()
	return nil
}

// update wird aus der Monitor-Goroutine aufgerufen.
func (a *App) update(s psu.Snapshot) {
	a.mu.Lock()
	a.snap = s
	a.mu.Unlock()
	if !a.pending.Swap(true) {
		pPostMessageW.Call(a.msgWnd, wmUpdate, 0, 0)
	}
}

func (a *App) snapshot() psu.Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snap
}

func (a *App) createWindows() error {
	cursor, _, _ := pLoadCursorW.Call(0, idcArrow)
	for _, c := range []struct {
		name string
		proc func(hwnd, msg, wp, lp uintptr) uintptr
	}{{"QuietWattMsg", msgProc}, {"QuietWattPanel", overlayProc}} {
		wc := wndClassEx{WndProc: windows.NewCallback(c.proc), Instance: a.inst, Cursor: cursor, ClassName: utf16(c.name)}
		wc.Size = uint32(unsafe.Sizeof(wc))
		if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			return fmt.Errorf("RegisterClassEx %s: %w", c.name, err)
		}
	}
	// Kein Message-only-Fenster: TaskbarCreated wird nur an Top-Level-Fenster verteilt.
	a.msgWnd, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16("QuietWattMsg"))),
		uintptr(unsafe.Pointer(utf16("QuietWatt"))), wsPopup, 0, 0, 0, 0, 0, 0, a.inst, 0)
	if a.msgWnd == 0 {
		return fmt.Errorf("CreateWindowEx fehlgeschlagen")
	}
	a.taskbarCreated = registerMessage("TaskbarCreated")

	a.overlay, _, _ = pCreateWindowExW.Call(a.overlayExStyle(), uintptr(unsafe.Pointer(utf16("QuietWattPanel"))),
		uintptr(unsafe.Pointer(utf16("QuietWatt"))), wsPopup, 0, 0, 1, 1, 0, 0, a.inst, 0)
	if a.overlay == 0 {
		return fmt.Errorf("Overlay-Fenster fehlgeschlagen")
	}
	return nil
}

func registerMessage(name string) uint32 {
	r, _, _ := pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(utf16(name))))
	return uint32(r)
}

func (a *App) overlayExStyle() uintptr {
	s := uintptr(wsExLayered | wsExTopmost | wsExToolWindow | wsExNoActivate)
	if a.cfg.Locked {
		s |= wsExTransp
	}
	return s
}

// ---------- Anzeige ----------

func (a *App) refresh() {
	s := a.snapshot()
	a.updateTray(s)
	a.updateOverlay(s)
}

// values liefert Haupt- und Nebenwert gemäß Einstellung.
func (a *App) values(s psu.Snapshot) (main float64, mainOK bool, label string, other float64, otherOK bool, eff float64, effOK bool) {
	in, inOK := s.InputPower()
	out, outOK := s.OutputPower()
	if inOK && outOK && in > 0 {
		eff, effOK = out/in*100, true
	}
	if a.cfg.ShowOutput {
		return out, outOK, "Eingang", in, inOK, eff, effOK
	}
	return in, inOK, "Ausgang", out, outOK, eff, effOK
}

func (a *App) updateTray(s psu.Snapshot) {
	fresh := s.Fresh(staleAfter)
	main, ok, _, _, _, _, _ := a.values(s)
	text := "--"
	if fresh && ok {
		text = fmt.Sprintf("%.0f", main)
	}
	if text != a.iconText || a.icon == 0 {
		sz, _, _ := pGetSystemMetrics.Call(smCxSmIcon)
		c := color.Color(color.White)
		if lightTaskbar() {
			c = color.Black
		}
		if h := makeIcon(renderIcon(text, int(sz), c)); h != 0 {
			if a.icon != 0 {
				defer pDestroyIcon.Call(a.icon)
			}
			a.icon, a.iconText = h, text
		}
	}
	a.tip = tooltip(s, a.cfg.ShowOutput)
	a.notify()
}

func (a *App) notify() {
	nid := notifyIconData{Wnd: a.msgWnd, ID: 1, Flags: nifMsg | nifIcon | nifTip, CallbackMessage: wmTray, Icon: a.icon}
	nid.Size = uint32(unsafe.Sizeof(nid))
	copyUTF16(nid.Tip[:], a.tip)
	op := uintptr(nimModify)
	if !a.trayAdded {
		op = nimAdd
	}
	if r, _, _ := pShellNotifyIconW.Call(op, uintptr(unsafe.Pointer(&nid))); r != 0 {
		a.trayAdded = true
	} else if a.trayAdded {
		// Explorer neu gestartet o. ä.: neu anlegen.
		a.trayAdded = false
		if r, _, _ := pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid))); r != 0 {
			a.trayAdded = true
		}
	}
}

func (a *App) removeTray() {
	nid := notifyIconData{Wnd: a.msgWnd, ID: 1}
	nid.Size = uint32(unsafe.Sizeof(nid))
	pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	a.trayAdded = false
}

func num(v float64, prec int) string {
	return strings.Replace(fmt.Sprintf("%.*f", prec, v), ".", ",", 1)
}

func tooltip(s psu.Snapshot, showOutput bool) string {
	if !s.Fresh(staleAfter) {
		if s.Err != nil {
			return "Netzteil: keine Daten\n" + s.Err.Error()
		}
		return "Netzteil: " + s.Mode.String() + " …"
	}
	var b strings.Builder
	in, inOK := s.InputPower()
	out, outOK := s.OutputPower()
	if inOK {
		fmt.Fprintf(&b, "Eingang %s W", num(in, 0))
	}
	if outOK {
		fmt.Fprintf(&b, " · Ausgang %s W", num(out, 0))
		if inOK && in > 0 {
			fmt.Fprintf(&b, " (%s %%)", num(out/in*100, 0))
		}
	}
	b.WriteString("\n")
	if v, ok := s.Value(psu.SensorInputVolt); ok {
		fmt.Fprintf(&b, "%s V · ", num(v, 0))
	}
	if v, ok := s.Value(psu.SensorTemp); ok {
		fmt.Fprintf(&b, "%s °C · ", num(v, 0))
	}
	if v, ok := s.Value(psu.SensorFanRPM); ok {
		fmt.Fprintf(&b, "Lüfter %s rpm", num(v, 0))
	}
	fmt.Fprintf(&b, "\nModus: %s", s.Mode)
	return b.String()
}
