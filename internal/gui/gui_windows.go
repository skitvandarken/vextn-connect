//go:build windows

package gui

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/skitvandarken/vextn-connect/internal/activation"
	"github.com/skitvandarken/vextn-connect/internal/assets"
	"github.com/skitvandarken/vextn-connect/internal/config"
	"github.com/skitvandarken/vextn-connect/internal/diag"
	"github.com/skitvandarken/vextn-connect/internal/engine"
	"github.com/skitvandarken/vextn-connect/internal/version"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")

	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procShowWindow               = user32.NewProc("ShowWindow")
	procShowWindowAsync          = user32.NewProc("ShowWindowAsync")
	procRegisterWindowMessageW   = user32.NewProc("RegisterWindowMessageW")
	procUpdateWindow             = user32.NewProc("UpdateWindow")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procSendMessageW             = user32.NewProc("SendMessageW")
	procSetWindowTextW           = user32.NewProc("SetWindowTextW")
	procGetWindowTextLengthW     = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procEnableWindow             = user32.NewProc("EnableWindow")
	procLoadCursorW              = user32.NewProc("LoadCursorW")
	procMessageBoxW              = user32.NewProc("MessageBoxW")
	procFindWindowW              = user32.NewProc("FindWindowW")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procSetTimer                 = user32.NewProc("SetTimer")
	procKillTimer                = user32.NewProc("KillTimer")
	procCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	procAppendMenuW              = user32.NewProc("AppendMenuW")
	procTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	procDestroyMenu              = user32.NewProc("DestroyMenu")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procGetDpiForSystem          = user32.NewProc("GetDpiForSystem")
	procSetProcessDpiAwareCtx    = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procCreateMutexW             = kernel32.NewProc("CreateMutexW")
	procCreateFontW              = gdi32.NewProc("CreateFontW")
	procGetStockObject           = gdi32.NewProc("GetStockObject")
	procShellNotifyIconW         = shell32.NewProc("Shell_NotifyIconW")
	procInitCommonControlsEx     = comctl32.NewProc("InitCommonControlsEx")
)

const (
	wsOverlappedWindow = 0x00CF0000
	wsMaximizeBox      = 0x00010000
	wsThickFrame       = 0x00040000
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsTabStop          = 0x00010000
	wsVScroll          = 0x00200000
	wsBorder           = 0x00800000
	wsExClientEdge     = 0x00000200

	bsPushButton    = 0x00000000
	bsDefPushButton = 0x00000001
	bsGroupBox      = 0x00000007
	esAutoHScroll   = 0x0080
	esMultiline     = 0x0004
	esReadOnly      = 0x0800
	esAutoVScroll   = 0x0040

	wmNull            = 0x0000
	wmDestroy         = 0x0002
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmSetFont         = 0x0030
	wmSetIcon         = 0x0080
	emSetLimitText    = 0x00C5
	wmCommand         = 0x0111
	wmTimer           = 0x0113
	wmLButtonUp       = 0x0202
	wmRButtonUp       = 0x0205
	wmLButtonDl       = 0x0203
	wmApp             = 0x8000
	wmAppTray         = wmApp + 1
	wmAppSyncUI       = wmApp + 2
	wmAppShow         = wmApp + 3
	wmAppDialog       = wmApp + 4
	wmAppCopyResult   = wmApp + 5
	wmAppClearCode    = wmApp + 6

	maxUILogBytes = 64 * 1024

	swShow    = 5
	swHide    = 0
	swRestore = 9

	idcArrow      = 32512
	colorBtnFace  = 15
	fwNormal      = 400
	fwSemiBold    = 600
	fwBold        = 700
	defaultCharSt = 1
	clearTypeQ    = 5

	mbOK          = 0x00000000
	mbYesNo       = 0x00000004
	mbIconInfo    = 0x00000040
	mbIconWarning = 0x00000030
	mbIconError   = 0x00000010
	idYes         = 6

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002
	nifMsg    = 0x00000001
	nifIcon   = 0x00000002
	nifTip    = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	tpmRightBtn = 0x0002

	errorAlreadyExists = 183
	smCXScreen         = 0
	smCYScreen         = 1

	idBtnConnect    = 101
	idBtnDisconnect = 102
	idBtnDiagnose   = 103
	idBtnRepair     = 104
	idBtnCopy       = 105
	idBtnActivate   = 106
	idBtnRefresh    = 107
	idEditCode      = 201
	idEditLog       = 202
	idLblStatus     = 301
	idLblMeta       = 302
	idTimerRefresh  = 401

	idTrayOpen       = 501
	idTrayConnect    = 502
	idTrayDisconnect = 503
	idTrayRepair     = 504
	idTrayDiagnose   = 505
	idTrayExit       = 506
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct{ x, y int32 }

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type initCommonControlsEx struct {
	dwSize uint32
	dwICC  uint32
}

// notifyIconDataW corresponde ao layout oficial NOTIFYICONDATAW_V2
// (952 bytes em 64-bit, 936 bytes em 32-bit).
type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
}

const (
	trayOpAdd = iota
	trayOpModify
	trayOpRemove
)

type trayOp struct {
	kind  int
	tip   string
	force bool
}

type uiDialog struct {
	title string
	body  string
	flags uintptr
}

type app struct {
	eng  *engine.Engine
	diag *diag.Runner

	hwnd          uintptr
	hIcon         uintptr
	hFont         uintptr
	hFontBold     uintptr
	hFontTitle    uintptr
	hFontMono     uintptr
	hLblStatus    uintptr
	hLblMeta      uintptr
	hEditCode     uintptr
	hEditLog      uintptr
	actionButtons []uintptr
	dpi           int32

	// Cache exclusivo da thread da UI para evitar redesenhos e IPC redundantes.
	shownStatus string
	shownMeta   string
	shownLog    string
	shownTip    string
	shownBusy   bool
	shownInit   bool

	syncPending atomic.Bool

	mu             sync.Mutex
	busy           bool
	refreshing     bool
	lastStatus     engine.Status
	lastReport     *diag.Report
	statusText     string
	metaText       string
	logText        string
	trayTip        string
	pendingDialogs []uiDialog
	pendingCopy    string
	quitting       bool
	trayAdded      bool

	trayMu     sync.Mutex
	trayClosed bool
	trayCh     chan trayOp
	trayStop   chan struct{}
	trayDone   chan struct{}
	taskbarMsg uint32
}

var globalApp *app

func logAsync(level, msg string) {
	go config.AppendLog(level, msg)
}

func Run(eng *engine.Engine) error {
	// No Win32, todas as janelas pertencem a OS thread que as criou e
	// GetMessageW le apenas a fila dessa thread. Fixar a goroutine impede
	// que o scheduler do Go migre o loop de mensagens e congele a janela.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Garantir instancia unica da GUI. Nunca chamar API sincrona para a janela
	// existente: se ela estiver ocupada, esta segunda instancia tambem ficaria
	// presa e o Windows marcaria as duas como "Nao Responder".
	mtxName, _ := syscall.UTF16PtrFromString(`Local\vextn-connect-gui`)
	_, _, lastErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(mtxName)))
	if errno, ok := lastErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		cls, _ := syscall.UTF16PtrFromString("VextnConnectWindow")
		if existing, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0); existing != 0 {
			procShowWindowAsync.Call(existing, swRestore)
			procPostMessageW.Call(existing, wmAppShow, 0, 0)
			config.AppendLog("info", "gui: instancia ja em execucao; pedido de foco enviado")
		}
		return nil
	}
	logAsync("info", "gui: a iniciar "+version.Full())

	// DPI awareness (Per-Monitor v2 = -4) + Common Controls v6.
	if procSetProcessDpiAwareCtx.Find() == nil {
		neg4 := ^uintptr(3)
		procSetProcessDpiAwareCtx.Call(neg4)
	}
	icc := initCommonControlsEx{dwSize: uint32(unsafe.Sizeof(initCommonControlsEx{})), dwICC: 0x0000FFFF}
	procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))

	a := &app{
		eng:  eng,
		diag: diag.New(eng),
		dpi:  96,
	}
	if procGetDpiForSystem.Find() == nil {
		if d, _, _ := procGetDpiForSystem.Call(); d >= 96 {
			a.dpi = int32(d)
		}
	}
	globalApp = a

	hInst, _, _ := procGetModuleHandleW.Call(0)
	a.hIcon = loadEmbeddedIcon(assets.IconICO, a.s(32))
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	className, _ := syscall.UTF16PtrFromString("VextnConnectWindow")

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hInst,
		hIcon:         a.hIcon,
		hIconSm:       a.hIcon,
		hCursor:       cursor,
		hbrBackground: colorBtnFace + 1,
		lpszClassName: className,
	}
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("RegisterClassExW: %v", err)
	}

	winW := a.s(700)
	winH := a.s(640)
	scrW, _, _ := procGetSystemMetrics.Call(smCXScreen)
	scrH, _, _ := procGetSystemMetrics.Call(smCYScreen)
	posX := (int32(scrW) - winW) / 2
	posY := (int32(scrH) - winH) / 2
	if posX < 20 {
		posX = 20
	}
	if posY < 20 {
		posY = 20
	}

	title, _ := syscall.UTF16PtrFromString("vextn Connect — Rede Privada")
	style := uint32(wsOverlappedWindow) &^ uint32(wsMaximizeBox|wsThickFrame)
	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		uintptr(style),
		uintptr(posX), uintptr(posY), uintptr(winW), uintptr(winH),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %v", err)
	}
	a.hwnd = hwnd
	logAsync("info", "gui: janela criada")
	if a.hIcon != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, 0, a.hIcon)
		procSendMessageW.Call(hwnd, wmSetIcon, 1, a.hIcon)
	}

	a.trayCh = make(chan trayOp, 64)
	a.trayStop = make(chan struct{})
	a.trayDone = make(chan struct{})
	go a.trayWorker()
	if msgName, err := syscall.UTF16PtrFromString("TaskbarCreated"); err == nil {
		if r, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(msgName))); r != 0 {
			a.taskbarMsg = uint32(r)
		}
	}

	a.initFonts()
	a.buildControls(hInst)
	procSetTimer.Call(hwnd, idTimerRefresh, 15000, 0)

	// Mostrar a janela antes de qualquer chamada ao explorador (bandeja).
	// Shell_NotifyIconW e sincrono com o explorer; se o ambiente de trabalho
	// estiver lento, a janela continua a responder porque a bandeja corre num
	// fio proprio (trayWorker).
	procShowWindow.Call(hwnd, swShow)
	procUpdateWindow.Call(hwnd)
	logAsync("info", "gui: janela visivel")
	a.addTrayIcon()

	a.refreshAsync()

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	// Remocao best-effort do icone, sem prender o encerramento se o explorer
	// estiver bloqueado.
	a.closeTray()
	return nil
}

func (a *app) s(px int32) int32 {
	return (px * a.dpi) / 96
}

func (a *app) initFonts() {
	mk := func(pt int32, weight int32, face string) uintptr {
		h := -((pt * a.dpi) / 72)
		fPtr, _ := syscall.UTF16PtrFromString(face)
		r, _, _ := procCreateFontW.Call(
			uintptr(h), 0, 0, 0, uintptr(weight),
			0, 0, 0, defaultCharSt, 0, 0, clearTypeQ, 0,
			uintptr(unsafe.Pointer(fPtr)),
		)
		return r
	}
	a.hFont = mk(9, fwNormal, "Segoe UI")
	a.hFontBold = mk(9, fwSemiBold, "Segoe UI")
	a.hFontTitle = mk(13, fwBold, "Segoe UI")
	a.hFontMono = mk(9, fwNormal, "Consolas")
}

func (a *app) buildControls(hInst uintptr) {
	pad := a.s(16)
	innerW := a.s(652)

	// Seccao 1: Estado da ligacao
	a.createCtrl(hInst, "BUTTON", "Estado da ligacao", wsChild|wsVisible|bsGroupBox, pad, a.s(10), innerW, a.s(158), 0, a.hFontBold)
	a.hLblStatus = a.createCtrl(hInst, "STATIC", "A verificar estado...", wsChild|wsVisible, pad+a.s(14), a.s(34), innerW-a.s(28), a.s(28), idLblStatus, a.hFontTitle)
	a.hLblMeta = a.createCtrl(hInst, "STATIC", "A carregar configuracao vextn...", wsChild|wsVisible, pad+a.s(14), a.s(64), innerW-a.s(28), a.s(48), idLblMeta, a.hFont)

	btnY := a.s(122)
	btnH := a.s(32)
	bConnect := a.createCtrl(hInst, "BUTTON", "Ligar", wsChild|wsVisible|wsTabStop|bsPushButton, pad+a.s(14), btnY, a.s(86), btnH, idBtnConnect, a.hFontBold)
	bDisconn := a.createCtrl(hInst, "BUTTON", "Desligar", wsChild|wsVisible|wsTabStop|bsPushButton, pad+a.s(108), btnY, a.s(92), btnH, idBtnDisconnect, a.hFont)
	bDiag := a.createCtrl(hInst, "BUTTON", "Diagnosticar", wsChild|wsVisible|wsTabStop|bsPushButton, pad+a.s(208), btnY, a.s(110), btnH, idBtnDiagnose, a.hFont)
	bRepair := a.createCtrl(hInst, "BUTTON", "Reparar ligacao", wsChild|wsVisible|wsTabStop|bsDefPushButton, pad+a.s(326), btnY, a.s(134), btnH, idBtnRepair, a.hFontBold)
	bCopy := a.createCtrl(hInst, "BUTTON", "Copiar relatorio", wsChild|wsVisible|wsTabStop|bsPushButton, pad+a.s(468), btnY, a.s(124), btnH, idBtnCopy, a.hFont)
	bRef := a.createCtrl(hInst, "BUTTON", "Atualizar", wsChild|wsVisible|wsTabStop|bsPushButton, pad+a.s(598), btnY, a.s(42), btnH, idBtnRefresh, a.hFont)
	setText(bRef, "↻")

	// Seccao 2: Ativacao / Reativacao
	a.createCtrl(hInst, "BUTTON", "Ativar ou reativar maquina (sem conta no portal)", wsChild|wsVisible|bsGroupBox, pad, a.s(178), innerW, a.s(108), 0, a.hFontBold)
	a.createCtrl(hInst, "STATIC", "Cole o Codigo de Ativacao vextn (vextn1:...) ou o comando de ativacao gerado no portal:", wsChild|wsVisible, pad+a.s(14), a.s(202), innerW-a.s(28), a.s(20), 0, a.hFont)
	a.hEditCode = a.createCtrlEx(hInst, wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll, pad+a.s(14), a.s(226), a.s(462), a.s(28), idEditCode, a.hFontMono)
	bActivate := a.createCtrl(hInst, "BUTTON", "Ativar / Reativar", wsChild|wsVisible|wsTabStop|bsPushButton, pad+a.s(486), a.s(224), a.s(152), a.s(32), idBtnActivate, a.hFontBold)
	a.createCtrl(hInst, "STATIC", "Nota: a chave de ativacao e usada apenas uma vez e nunca e guardada no disco.", wsChild|wsVisible, pad+a.s(14), a.s(260), innerW-a.s(28), a.s(18), 0, a.hFont)

	// Seccao 3: Diagnostico (5 testes) e logs
	a.createCtrl(hInst, "BUTTON", "Diagnostico (5 verificacoes) e registo de acoes", wsChild|wsVisible|bsGroupBox, pad, a.s(296), innerW, a.s(276), 0, a.hFontBold)
	a.hEditLog = a.createCtrlEx(hInst, wsExClientEdge, "EDIT", "A carregar diagnostico...", wsChild|wsVisible|wsVScroll|esMultiline|esReadOnly|esAutoVScroll, pad+a.s(14), a.s(320), innerW-a.s(28), a.s(238), idEditLog, a.hFontMono)
	// Remover limite padrao (~30 KB) do controlo EDIT multilinha.
	procSendMessageW.Call(a.hEditLog, emSetLimitText, 0, 0)

	// Rodape
	footer := fmt.Sprintf("vextn Connect %s  ·  Fechar minimiza para a bandeja do sistema", version.Version)
	a.createCtrl(hInst, "STATIC", footer, wsChild|wsVisible, pad, a.s(578), innerW, a.s(20), 0, a.hFont)

	a.actionButtons = []uintptr{bConnect, bDisconn, bDiag, bRepair, bCopy, bActivate, bRef}
}

func (a *app) createCtrl(hInst uintptr, cls, text string, style uint32, x, y, w, h int32, id uintptr, font uintptr) uintptr {
	return a.createCtrlEx(hInst, 0, cls, text, style, x, y, w, h, id, font)
}

func (a *app) createCtrlEx(hInst uintptr, exStyle uint32, cls, text string, style uint32, x, y, w, h int32, id uintptr, font uintptr) uintptr {
	cPtr, _ := syscall.UTF16PtrFromString(cls)
	tPtr, _ := syscall.UTF16PtrFromString(text)
	hwnd, _, _ := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(cPtr)),
		uintptr(unsafe.Pointer(tPtr)),
		uintptr(style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		a.hwnd, id, hInst, 0,
	)
	if font != 0 {
		procSendMessageW.Call(hwnd, wmSetFont, font, 1)
	}
	return hwnd
}

func wndProc(hwnd uintptr, umsg uint32, wParam, lParam uintptr) uintptr {
	a := globalApp
	if a == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(umsg), wParam, lParam)
		return r
	}
	if a.taskbarMsg != 0 && umsg == a.taskbarMsg {
		// O explorer reiniciou: forcar novo registo mesmo que added == true.
		a.mu.Lock()
		tip := a.trayTip
		a.mu.Unlock()
		if tip == "" {
			tip = "vextn Connect"
		}
		a.queueTray(trayOp{kind: trayOpAdd, tip: tip, force: true})
		return 0
	}
	switch umsg {
	case wmTimer:
		if wParam == idTimerRefresh {
			a.refreshAsync()
		}
		return 0
	case wmAppSyncUI:
		a.applyUIState()
		return 0
	case wmAppShow:
		a.showMainWindow()
		return 0
	case wmAppDialog:
		a.flushDialogs()
		return 0
	case wmAppCopyResult:
		a.handleCopyResult()
		return 0
	case wmAppClearCode:
		setText(a.hEditCode, "")
		return 0
	case wmAppTray:
		switch uint32(lParam) {
		case wmLButtonUp, wmLButtonDl:
			a.showMainWindow()
		case wmRButtonUp:
			a.showTrayMenu()
		}
		return 0
	case wmCommand:
		id := wParam & 0xFFFF
		switch id {
		case idBtnConnect, idTrayConnect:
			a.runConnect()
		case idBtnDisconnect, idTrayDisconnect:
			a.runDisconnect()
		case idBtnDiagnose, idTrayDiagnose:
			a.showMainWindow()
			a.runDiagnose()
		case idBtnRepair, idTrayRepair:
			a.showMainWindow()
			a.runRepair()
		case idBtnCopy:
			a.runCopyReport()
		case idBtnActivate:
			a.runActivate()
		case idBtnRefresh:
			a.refreshAsync()
		case idTrayOpen:
			a.showMainWindow()
		case idTrayExit:
			a.quitting = true
			a.removeTrayIcon()
			procKillTimer.Call(hwnd, idTimerRefresh)
			procDestroyWindow.Call(hwnd)
		}
		return 0
	case wmQueryEndSession:
		return 1
	case wmEndSession:
		if wParam != 0 {
			a.quitting = true
			a.removeTrayIcon()
			procKillTimer.Call(hwnd, idTimerRefresh)
			procDestroyWindow.Call(hwnd)
		}
		return 0
	case wmClose:
		if !a.quitting {
			procShowWindow.Call(hwnd, swHide)
			return 0
		}
		a.removeTrayIcon()
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		a.removeTrayIcon()
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(umsg), wParam, lParam)
	return r
}

func (a *app) showMainWindow() {
	procShowWindow.Call(a.hwnd, swRestore)
	procSetForegroundWindow.Call(a.hwnd)
}

func (a *app) showTrayMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	addItem := func(id uintptr, label string) {
		p, _ := syscall.UTF16PtrFromString(label)
		procAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(p)))
	}
	addItem(idTrayOpen, "Abrir vextn Connect")
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	addItem(idTrayConnect, "Ligar")
	addItem(idTrayDisconnect, "Desligar")
	addItem(idTrayRepair, "Reparar ligacao")
	addItem(idTrayDiagnose, "Diagnosticar (5 testes)")
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	addItem(idTrayExit, "Sair")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(a.hwnd)
	procTrackPopupMenu.Call(menu, tpmRightBtn, uintptr(pt.x), uintptr(pt.y), 0, a.hwnd, 0)
	// KB135788: garante que o menu da bandeja fecha ao clicar fora.
	procPostMessageW.Call(a.hwnd, wmNull, 0, 0)
}

func (a *app) addTrayIcon() {
	a.queueTray(trayOp{kind: trayOpAdd, tip: "vextn Connect"})
}

func (a *app) updateTrayTip(tip string) {
	a.queueTray(trayOp{kind: trayOpModify, tip: tip})
}

func (a *app) removeTrayIcon() {
	a.queueTray(trayOp{kind: trayOpRemove})
}

func (a *app) queueTray(op trayOp) {
	a.trayMu.Lock()
	defer a.trayMu.Unlock()
	if a.trayClosed || a.trayCh == nil {
		return
	}
	// Nunca bloquear o fio da interface se o fio da bandeja estiver preso no
	// explorer: as operacoes antigas sao descartadas e o estado mais recente
	// volta a ser enviado no proximo refrescamento (15 s).
	select {
	case a.trayCh <- op:
	default:
	}
}

func (a *app) closeTray() {
	a.trayMu.Lock()
	if a.trayClosed {
		a.trayMu.Unlock()
		return
	}
	a.trayClosed = true
	if a.trayCh != nil {
		select {
		case a.trayCh <- trayOp{kind: trayOpRemove}:
		default:
		}
		close(a.trayCh)
	}
	if a.trayStop != nil {
		close(a.trayStop)
	}
	done := a.trayDone
	a.trayMu.Unlock()

	if done != nil {
		select {
		case <-done:
		case <-time.After(400 * time.Millisecond):
		}
	}
}

func (a *app) shellNotify(flag uint32, tip string, icon uintptr) bool {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = a.hwnd
	nid.uID = 1
	switch flag {
	case nimAdd:
		nid.uFlags = nifMsg | nifIcon | nifTip
		nid.uCallbackMessage = wmAppTray
		nid.hIcon = icon
		copyUTF16(nid.szTip[:], tip)
	case nimModify:
		nid.uFlags = nifTip
		copyUTF16(nid.szTip[:], tip)
	}
	r, _, _ := procShellNotifyIconW.Call(uintptr(flag), uintptr(unsafe.Pointer(&nid)))
	return r != 0
}

func (a *app) isTrayAdded() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.trayAdded
}

func (a *app) setTrayAdded(v bool) {
	a.mu.Lock()
	a.trayAdded = v
	a.mu.Unlock()
}

// trayWorker e o unico fio que fala com o explorer para o icone da bandeja.
// Se o explorer estiver lento ou reiniciar, so este fio espera; a janela e o
// resto da aplicacao continuam a responder.
func (a *app) trayWorker() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(a.trayDone)
	added := false
	lastTip := ""
	for op := range a.trayCh {
		switch op.kind {
		case trayOpAdd:
			if op.force {
				added = false
			}
			if added {
				continue
			}
			ok := a.shellNotify(nimAdd, op.tip, a.hIcon)
			for attempt := 0; !ok && attempt < 15; attempt++ {
				timer := time.NewTimer(2 * time.Second)
				select {
				case <-a.trayStop:
					timer.Stop()
					return
				case <-timer.C:
				}
				ok = a.shellNotify(nimAdd, op.tip, a.hIcon)
			}
			added = ok
			a.setTrayAdded(ok)
			if ok {
				lastTip = op.tip
				logAsync("info", "gui: icone da bandeja registado")
			} else {
				logAsync("warn", "gui: nao foi possivel registar o icone da bandeja")
			}
		case trayOpModify:
			if !added || op.tip == lastTip {
				continue
			}
			if a.shellNotify(nimModify, op.tip, 0) {
				lastTip = op.tip
			}
		case trayOpRemove:
			if added {
				a.shellNotify(nimDelete, "", 0)
				added = false
				lastTip = ""
				a.setTrayAdded(false)
			}
		}
	}
}

func (a *app) setBusy(busy bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if busy && a.busy {
		return false
	}
	a.busy = busy
	return true
}

func (a *app) postSync() {
	if a.hwnd == 0 {
		return
	}
	if a.syncPending.CompareAndSwap(false, true) {
		procPostMessageW.Call(a.hwnd, wmAppSyncUI, 0, 0)
	}
}

func (a *app) applyUIState() {
	a.syncPending.Store(false)

	a.mu.Lock()
	busy := a.busy
	stTxt := a.statusText
	metaTxt := a.metaText
	logTxt := a.logText
	tip := a.trayTip
	a.mu.Unlock()

	if stTxt != "" && stTxt != a.shownStatus {
		setText(a.hLblStatus, stTxt)
		a.shownStatus = stTxt
	}
	if metaTxt != "" && metaTxt != a.shownMeta {
		setText(a.hLblMeta, metaTxt)
		a.shownMeta = metaTxt
	}
	if logTxt != "" && logTxt != a.shownLog {
		setText(a.hEditLog, logTxt)
		a.shownLog = logTxt
	}
	if tip != "" && tip != a.shownTip {
		a.updateTrayTip(tip)
		a.shownTip = tip
	}
	if !a.shownInit || busy != a.shownBusy {
		var en uintptr = 1
		if busy {
			en = 0
		}
		for _, b := range a.actionButtons {
			procEnableWindow.Call(b, en)
		}
		a.shownBusy = busy
		a.shownInit = true
	}
}

func (a *app) appendLogLine(line string) {
	a.mu.Lock()
	ts := time.Now().Format("15:04:05")
	clean := activation.Redact(strings.TrimSpace(line))
	if a.logText == "" {
		a.logText = fmt.Sprintf("[%s] %s", ts, clean)
	} else {
		a.logText += "\r\n" + fmt.Sprintf("[%s] %s", ts, clean)
	}
	if len(a.logText) > maxUILogBytes {
		cut := len(a.logText) - maxUILogBytes
		if idx := strings.Index(a.logText[cut:], "\n"); idx >= 0 && cut+idx+1 < len(a.logText) {
			a.logText = a.logText[cut+idx+1:]
		} else {
			a.logText = a.logText[cut:]
		}
	}
	a.mu.Unlock()
	a.postSync()
}

func (a *app) refreshAsync() {
	a.mu.Lock()
	if a.busy || a.refreshing {
		a.mu.Unlock()
		return
	}
	a.refreshing = true
	a.mu.Unlock()

	go func() {
		defer func() {
			a.mu.Lock()
			a.refreshing = false
			a.mu.Unlock()
		}()
		st := a.eng.Status(context.Background())
		a.mu.Lock()
		if a.busy {
			a.mu.Unlock()
			return
		}
		a.mu.Unlock()
		a.storeStatus(st)
		a.postSync()
	}()
}

func (a *app) storeStatus(st engine.Status) {
	ip := st.PrimaryIP()
	if ip == "" {
		ip = "—"
	}
	srv := st.ServerURL
	if srv == "" {
		srv = "Nao configurado"
	}
	host := st.Hostname
	if host == "" {
		host = "—"
	}
	mode := st.TunnelMode
	if mode == "" {
		mode = "—"
	}

	prefix := "● "
	if st.Connected {
		prefix = "● [OK] "
	} else if st.NeedsReauth || (!st.ServiceRunning && st.Installed) {
		prefix = "▲ [ATENCAO] "
	}

	tip := "vextn · " + st.StateLabel()
	if st.Connected && ip != "—" {
		tip = fmt.Sprintf("vextn · Ligado (%s)", ip)
	}

	a.mu.Lock()
	a.lastStatus = st
	a.statusText = prefix + st.StateLabel()
	a.metaText = fmt.Sprintf("Plano de controlo: %s\r\nMaquina: %s   |   IP privado: %s   |   Tunel: %s", srv, host, ip, mode)
	a.trayTip = tip
	if a.logText == "" {
		a.logText = "Pronto. Clique em 'Diagnosticar' para executar os 5 testes ou 'Reparar ligacao' em caso de falha."
	}
	a.mu.Unlock()
}

func (a *app) runConnect() {
	if !a.setBusy(true) {
		return
	}
	a.mu.Lock()
	a.logText = ""
	a.mu.Unlock()
	a.postSync()
	go func() {
		defer func() {
			a.setBusy(false)
			a.postSync()
		}()
		config.AppendLog("info", "gui: ligar")
		err := a.eng.Connect(context.Background(), a.appendLogLine)
		if err != nil {
			config.AppendLog("error", "gui: ligar: "+err.Error())
			a.appendLogLine("ERRO: " + err.Error())
		}
		a.storeStatus(a.eng.Status(context.Background()))
	}()
}

func (a *app) runDisconnect() {
	if !a.setBusy(true) {
		return
	}
	a.mu.Lock()
	a.logText = ""
	a.mu.Unlock()
	a.postSync()
	go func() {
		defer func() {
			a.setBusy(false)
			a.postSync()
		}()
		config.AppendLog("info", "gui: desligar")
		err := a.eng.Disconnect(context.Background(), a.appendLogLine)
		if err != nil {
			config.AppendLog("error", "gui: desligar: "+err.Error())
			a.appendLogLine("ERRO: " + err.Error())
		}
		a.storeStatus(a.eng.Status(context.Background()))
	}()
}

func (a *app) runDiagnose() {
	if !a.setBusy(true) {
		return
	}
	a.mu.Lock()
	a.logText = "A executar 5 verificacoes de diagnostico..."
	a.mu.Unlock()
	a.postSync()
	go func() {
		defer func() {
			a.setBusy(false)
			a.postSync()
		}()
		rep := a.diag.Run(context.Background(), true)
		a.storeStatus(rep.Status)
		a.mu.Lock()
		a.lastReport = &rep
		a.logText = diag.FormatReport(rep)
		a.mu.Unlock()
	}()
}

func (a *app) runRepair() {
	if !a.eng.Sys.IsAdmin() {
		if !a.confirmUAC("A reparacao completa reinicia o servico do motor de rede e reaplica as politicas de rede.\n\nDeseja autorizar privilegios de Administrador (UAC)?") {
			return
		}
		if !a.setBusy(true) {
			return
		}
		a.mu.Lock()
		a.logText = ""
		a.mu.Unlock()
		a.appendLogLine("A pedir autorizacao de Administrador (UAC)...")
		go func() {
			defer func() {
				a.setBusy(false)
				a.postSync()
			}()
			if err := engine.ElevateSelf([]string{"repair"}); err != nil {
				a.appendLogLine("FALHA: " + err.Error())
				a.postDialog("Elevacao recusada", err.Error(), mbOK|mbIconError)
				return
			}
			a.appendLogLine("Reparacao iniciada com privilegios de Administrador. A aguardar conclusao...")
			time.Sleep(5 * time.Second)
			a.storeStatus(a.eng.Status(context.Background()))
		}()
		return
	}
	if !a.setBusy(true) {
		return
	}
	a.mu.Lock()
	a.logText = ""
	a.mu.Unlock()
	a.postSync()
	go func() {
		defer func() {
			a.setBusy(false)
			a.postSync()
		}()
		config.AppendLog("info", "gui: reparar ligacao")
		if err := a.eng.Repair(context.Background(), a.appendLogLine); err != nil {
			config.AppendLog("error", "gui: reparar: "+err.Error())
			a.appendLogLine("FALHA: " + err.Error())
		}
		rep := a.diag.Run(context.Background(), false)
		a.storeStatus(rep.Status)
		a.mu.Lock()
		a.lastReport = &rep
		a.logText += "\r\n\r\n" + diag.FormatReport(rep)
		a.mu.Unlock()
	}()
}

func (a *app) runActivate() {
	raw := strings.TrimSpace(getText(a.hEditCode))
	payload, err := activation.Parse(raw)
	if err != nil {
		a.showError("Codigo de ativacao invalido", err.Error())
		return
	}

	if !a.eng.Sys.IsAdmin() {
		if !a.confirmUAC("A ativacao grava as politicas Windows e liga o servico do motor de rede em modo permanente.\n\nDeseja autorizar privilegios de Administrador (UAC)?") {
			return
		}
		if !a.setBusy(true) {
			return
		}
		a.mu.Lock()
		a.logText = ""
		a.mu.Unlock()
		a.appendLogLine("A pedir autorizacao de Administrador (UAC)...")
		go func() {
			defer func() {
				a.setBusy(false)
				a.postSync()
			}()
			// Passa codigo via ficheiro temporario (nunca em argumentos de processo).
			tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("vextn-code-%d.tmp", time.Now().UnixNano()))
			if werr := os.WriteFile(tmpPath, []byte(raw), 0o600); werr != nil {
				a.appendLogLine("FALHA: " + werr.Error())
				a.postDialog("Erro temporario", werr.Error(), mbOK|mbIconError)
				return
			}
			if err := engine.ElevateSelf([]string{"activate", "--code-file", tmpPath}); err != nil {
				_ = os.Remove(tmpPath)
				a.appendLogLine("FALHA: " + err.Error())
				a.postDialog("Elevacao recusada", err.Error(), mbOK|mbIconError)
				return
			}
			if a.hwnd != 0 {
				procPostMessageW.Call(a.hwnd, wmAppClearCode, 0, 0)
			}
			a.appendLogLine("Ativacao iniciada com privilegios de Administrador...")
			time.Sleep(6 * time.Second)
			a.storeStatus(a.eng.Status(context.Background()))
		}()
		return
	}

	if !a.setBusy(true) {
		return
	}
	setText(a.hEditCode, "")
	a.mu.Lock()
	a.logText = ""
	a.mu.Unlock()
	a.postSync()
	go func() {
		defer func() {
			a.setBusy(false)
			a.postSync()
		}()
		config.AppendLog("info", "gui: ativar maquina")
		if err := a.eng.Activate(context.Background(), payload, a.appendLogLine); err != nil {
			config.AppendLog("error", "gui: ativar: "+err.Error())
			a.appendLogLine("FALHA: " + err.Error())
		} else {
			if exe, e := os.Executable(); e == nil {
				if werr := a.eng.Sys.InstallWatchdogTask(context.Background(), exe); werr != nil {
					a.appendLogLine("Aviso ao registar watchdog: " + werr.Error())
				} else {
					a.appendLogLine("Watchdog de auto-recuperacao ativado (a cada 2 min).")
				}
			}
		}
		rep := a.diag.Run(context.Background(), false)
		a.storeStatus(rep.Status)
		a.mu.Lock()
		a.lastReport = &rep
		a.logText += "\r\n\r\n" + diag.FormatReport(rep)
		a.mu.Unlock()
	}()
}

func (a *app) runCopyReport() {
	if !a.setBusy(true) {
		return
	}
	a.mu.Lock()
	a.logText = "A gerar relatorio de diagnostico..."
	a.mu.Unlock()
	a.postSync()
	go func() {
		defer func() {
			a.setBusy(false)
			a.postSync()
		}()
		rep := a.diag.Run(context.Background(), true)
		txt := diag.FormatReport(rep)
		a.storeStatus(rep.Status)
		a.mu.Lock()
		a.lastReport = &rep
		a.logText = txt
		a.pendingCopy = txt
		a.mu.Unlock()
		if a.hwnd != 0 {
			procPostMessageW.Call(a.hwnd, wmAppCopyResult, 0, 0)
		}
	}()
}

func (a *app) postDialog(title, body string, flags uintptr) {
	a.mu.Lock()
	a.pendingDialogs = append(a.pendingDialogs, uiDialog{title: title, body: body, flags: flags})
	a.mu.Unlock()
	if a.hwnd != 0 {
		procPostMessageW.Call(a.hwnd, wmAppDialog, 0, 0)
	}
}

func (a *app) flushDialogs() {
	a.mu.Lock()
	if len(a.pendingDialogs) == 0 {
		a.mu.Unlock()
		return
	}
	dialogs := make([]uiDialog, len(a.pendingDialogs))
	copy(dialogs, a.pendingDialogs)
	a.pendingDialogs = nil
	a.mu.Unlock()

	for _, d := range dialogs {
		t, _ := syscall.UTF16PtrFromString(d.title)
		m, _ := syscall.UTF16PtrFromString(d.body)
		procMessageBoxW.Call(a.hwnd, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), d.flags)
	}
}

func (a *app) handleCopyResult() {
	a.mu.Lock()
	txt := a.pendingCopy
	a.pendingCopy = ""
	a.mu.Unlock()
	if txt == "" {
		return
	}
	if err := engine.CopyToClipboardWindow(a.hwnd, txt); err != nil {
		a.showError("Erro ao copiar", err.Error())
		return
	}
	a.showInfo("Relatorio copiado", "O relatorio de diagnostico (sem segredos) foi copiado para a area de transferencia.\n\nPode cola-lo diretamente numa mensagem ao administrador de rede.")
}

func (a *app) confirmUAC(msgText string) bool {
	t, _ := syscall.UTF16PtrFromString("Autorizacao de Administrador")
	m, _ := syscall.UTF16PtrFromString(msgText)
	r, _, _ := procMessageBoxW.Call(a.hwnd, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbYesNo|mbIconInfo)
	return r == idYes
}

func (a *app) showError(title, body string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(body)
	procMessageBoxW.Call(a.hwnd, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbOK|mbIconError)
}

func (a *app) showInfo(title, body string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(body)
	procMessageBoxW.Call(a.hwnd, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbOK|mbIconInfo)
}

func setText(hwnd uintptr, s string) {
	p, _ := syscall.UTF16PtrFromString(s)
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
}

func getText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func copyUTF16(dst []uint16, s string) {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

// loadEmbeddedIcon extrai a melhor entrada PNG do .ico embutido e cria um HICON Win32.
func loadEmbeddedIcon(ico []byte, desiredPx int32) uintptr {
	if len(ico) < 22 {
		return 0
	}
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	bestIdx := -1
	bestDiff := int32(1 << 30)
	for i := 0; i < count; i++ {
		off := 6 + i*16
		if off+16 > len(ico) {
			break
		}
		w := int32(ico[off])
		if w == 0 {
			w = 256
		}
		diff := w - desiredPx
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return 0
	}
	off := 6 + bestIdx*16
	resSize := binary.LittleEndian.Uint32(ico[off+8 : off+12])
	resOff := binary.LittleEndian.Uint32(ico[off+12 : off+16])
	if int(resOff+resSize) > len(ico) || resSize == 0 {
		return 0
	}
	chunk := ico[resOff : resOff+resSize]
	hIcon, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&chunk[0])),
		uintptr(len(chunk)),
		1,          // TRUE = icon
		0x00030000, // version
		uintptr(desiredPx),
		uintptr(desiredPx),
		0,
	)
	return hIcon
}
