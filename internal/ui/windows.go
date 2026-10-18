package ui

import (
	"image"
	"unsafe"

	"github.com/Pfannkuchensack/QuietWatt/internal/psu"
)

// makeIcon erzeugt ein HICON aus einem RGBA-Bild.
func makeIcon(img *image.RGBA) uintptr {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	color, bits := createDIB(w, h)
	if color == 0 {
		return 0
	}
	defer pDeleteObject.Call(color)
	toBGRA(bits, img, true)
	mask, _, _ := pCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, 0)
	defer pDeleteObject.Call(mask)
	ii := iconInfo{FIcon: 1, Mask: mask, Color: color}
	r, _, _ := pCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return r
}

func dpiScale(hwnd uintptr) float64 {
	d, _, _ := pGetDpiForWindow.Call(hwnd)
	if d == 0 {
		d, _, _ = pGetDpiForSystem.Call()
	}
	if d == 0 {
		return 1
	}
	return float64(d) / 96
}

func (a *App) overlayText(s psu.Snapshot) (string, string) {
	if !s.Fresh(staleAfter) {
		sub := s.Mode.String() + " …"
		if s.Err != nil {
			sub = "keine Daten"
		}
		return "– W", sub
	}
	main, ok, label, other, otherOK, eff, effOK := a.values(s)
	m := "– W"
	if ok {
		m = num(main, 0) + " W"
	}
	sub := ""
	if otherOK {
		sub = label + " " + num(other, 0) + " W"
	}
	if effOK {
		sub += " · η " + num(eff, 0) + " %"
	}
	return m, sub
}

func (a *App) updateOverlay(s psu.Snapshot) {
	if !a.cfg.Overlay {
		pShowWindow.Call(a.overlay, swHide)
		return
	}
	main, sub := a.overlayText(s)
	img := renderOverlay(main, sub, dpiScale(a.overlay), a.cfg.Opacity)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()

	hbm, bits := createDIB(w, h)
	if hbm == 0 {
		return
	}
	defer pDeleteObject.Call(hbm)
	toBGRA(bits, img, false)

	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen)
	mem, _, _ := pCreateCompatibleDC.Call(screen)
	defer pDeleteDC.Call(mem)
	old, _, _ := pSelectObject.Call(mem, hbm)
	defer pSelectObject.Call(mem, old)

	sz := size{int32(w), int32(h)}
	src := point{}
	blend := blendFunction{BlendOp: acSrcOver, SourceConstantAlpha: 255, AlphaFormat: acSrcAlpha}
	var dst *point // nil = Position beibehalten
	if !a.placed {
		p := a.initialPos(w)
		dst = &p
	} else if p, ok := a.anchorRight(w); ok {
		dst = &p
	}
	pUpdateLayeredWindow.Call(a.overlay, screen, uintptr(unsafe.Pointer(dst)), uintptr(unsafe.Pointer(&sz)),
		mem, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
	pShowWindow.Call(a.overlay, swShowNoActive)
}

// initialPos nimmt die gespeicherte Position, sofern sie noch auf einem Monitor liegt,
// sonst die rechte obere Ecke des Hauptbildschirms.
func (a *App) initialPos(w int) point {
	a.placed = true
	if a.cfg.HasPos {
		p := point{a.cfg.X, a.cfg.Y}
		if m, _, _ := pMonitorFromPoint.Call(uintptr(uint32(p.X))|uintptr(uint32(p.Y))<<32, monDefNull); m != 0 {
			return p
		}
	}
	cx, _, _ := pGetSystemMetrics.Call(0) // SM_CXSCREEN
	return point{int32(cx) - int32(w) - 24, 24}
}

// anchorRight hält bei einer Breitenänderung die rechte Kante fest, wenn das
// Overlay in der rechten Hälfte seines Monitors liegt (sonst wüchse es aus dem Bild).
func (a *App) anchorRight(w int) (point, bool) {
	var r rect
	pGetWindowRect.Call(a.overlay, uintptr(unsafe.Pointer(&r)))
	if int(r.Right-r.Left) == w {
		return point{}, false
	}
	mon, _, _ := pMonitorFromWindow.Call(a.overlay, monDefNearest)
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := pGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return point{}, false
	}
	if (r.Left+r.Right)/2 < (mi.Monitor.Left+mi.Monitor.Right)/2 {
		return point{}, false
	}
	return point{r.Right - int32(w), r.Top}, true
}

func (a *App) savePos() {
	var r rect
	pGetWindowRect.Call(a.overlay, uintptr(unsafe.Pointer(&r)))
	a.cfg.X, a.cfg.Y, a.cfg.HasPos = r.Left, r.Top, true
	a.save()
}

func (a *App) save() {
	if err := a.cfg.Save(); err != nil && a.log != nil {
		a.log.Printf("Einstellungen speichern: %v", err)
	}
}

func (a *App) applyLock() {
	idx := int(gwlExStyle) // negativer Index, Konvertierung erweitert das Vorzeichen
	pSetWindowLongPtrW.Call(a.overlay, uintptr(idx), a.overlayExStyle())
	pSetWindowPos.Call(a.overlay, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpFrameChanged)
}

// ---------- Menü ----------

func (a *App) showMenu(owner uintptr) {
	menu, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(menu)
	add := func(id int, text string, flags uintptr) {
		pAppendMenuW.Call(menu, mfString|flags, uintptr(id), uintptr(unsafe.Pointer(utf16(text))))
	}
	check := func(b bool) uintptr {
		if b {
			return mfChecked
		}
		return 0
	}
	s := a.snapshot()
	head := "Netzteil: keine Daten"
	if in, ok := s.InputPower(); ok && s.Fresh(staleAfter) {
		head = "Eingang " + num(in, 0) + " W"
		if out, ok := s.OutputPower(); ok {
			head += "  ·  Ausgang " + num(out, 0) + " W"
		}
	}
	add(idHeader, head, mfGrayed)
	pAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(idShowInput, "Eingangsleistung anzeigen", check(!a.cfg.ShowOutput))
	add(idShowOutput, "Ausgangsleistung anzeigen", check(a.cfg.ShowOutput))
	pAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(idOverlay, "Overlay anzeigen", check(a.cfg.Overlay))
	lockFlags := check(a.cfg.Locked)
	if !a.cfg.Overlay {
		lockFlags |= mfGrayed
	}
	add(idLocked, "Overlay fixieren (durchklickbar)", lockFlags)
	add(idAutostart, "Mit Windows starten", check(autostartEnabled()))
	pAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(idVersion, "QuietWatt "+Version, mfGrayed)
	add(idQuit, "Beenden", 0)

	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForegroundWindow.Call(owner)
	cmd, _, _ := pTrackPopupMenu.Call(menu, tpmRightButton|tpmReturnCmd, uintptr(pt.X), uintptr(pt.Y), 0, owner, 0)
	pPostMessageW.Call(owner, 0, 0, 0) // WM_NULL, damit das Menü korrekt schließt
	a.command(int(cmd))
}

func (a *App) command(id int) {
	switch id {
	case idShowInput, idShowOutput:
		a.cfg.ShowOutput = id == idShowOutput
	case idOverlay:
		a.cfg.Overlay = !a.cfg.Overlay
	case idLocked:
		a.cfg.Locked = !a.cfg.Locked
		a.applyLock()
	case idAutostart:
		if err := setAutostart(!autostartEnabled()); err != nil && a.log != nil {
			a.log.Printf("Autostart: %v", err)
		}
		return
	case idQuit:
		pDestroyWindow.Call(a.overlay)
		pDestroyWindow.Call(a.msgWnd)
		return
	default:
		return
	}
	a.iconText = "" // Icon neu zeichnen
	a.save()
	a.refresh()
}

// ---------- Fensterprozeduren ----------

func msgProc(hwnd, m, wp, lp uintptr) uintptr {
	a := app
	switch uint32(m) {
	case wmUpdate:
		a.pending.Store(false)
		a.refresh()
		return 0
	case wmTray:
		switch loword(lp) {
		case wmRButtonUp, wmContextMenu:
			a.showMenu(hwnd)
		case wmLButtonDblClk:
			a.command(idOverlay)
		}
		return 0
	case wmTimer:
		a.ticks++
		a.refresh() // veraltete Werte als "--" anzeigen
		if a.cfg.Overlay && a.ticks%5 == 0 {
			// Manche Vollbild-Programme drängen sich davor; Topmost erneuern.
			pSetWindowPos.Call(a.overlay, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		}
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	if a.taskbarCreated != 0 && uint32(m) == a.taskbarCreated {
		a.trayAdded = false
		a.notify()
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
}

const (
	wmNCRButtonUp     = 0x00a5
	wmNCLButtonDblClk = 0x00a3
)

func overlayProc(hwnd, m, wp, lp uintptr) uintptr {
	a := app
	switch uint32(m) {
	case wmNCHitTest:
		return htCaption // ganzes Panel zum Verschieben greifbar
	case wmNCLButtonDblClk:
		return 0 // kein Maximieren
	case wmNCRButtonUp, wmContextMenu:
		a.showMenu(a.msgWnd)
		return 0
	case wmExitSizeMove:
		a.savePos()
		return 0
	case wmDpiChanged, wmDisplayChange:
		a.refresh()
		return 0
	case wmClose:
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
}
