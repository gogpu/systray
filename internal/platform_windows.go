//go:build windows

package internal

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"image"
	_ "image/png"
	"log/slog"
	"math"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Win32 Shell_NotifyIconW message constants.
const (
	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nimSetVersion = 0x00000004
)

// NOTIFYICONDATA.uFlags constants.
const (
	nifMessage  = 0x00000001
	nifIcon     = 0x00000002
	nifTip      = 0x00000004
	nifState    = 0x00000008
	nifInfo     = 0x00000010
	nifRealtime = 0x00000040
	nifShowTip  = 0x00000080
)

// NOTIFYICONDATA.dwInfoFlags constants for balloon notification icons.
const (
	niifNone    = 0x00000000 // No icon
	niifInfo    = 0x00000001 // Info icon
	niifWarning = 0x00000002 // Warning icon
	niifError   = 0x00000003 // Error icon
	niifUser    = 0x00000004 // Use hBalloonIcon
)

// NOTIFYICONDATA.dwState / dwStateMask constants are reserved for future use.

// NOTIFYICON_VERSION_4 enables rich notification area behavior (Vista+):
// lParam carries the actual event in LOWORD, coordinates in HIWORD of wParam.
const notifyIconVersion4 = 4

// WM_USER base for tray callback messages.
// Each tray instance uses wmTrayCallback + its uid.
const wmTrayCallback = 0x0400 + 100 // WM_USER + 100

// Mouse messages used in tray wndProc (NOTIFYICON_VERSION_4 behavior).
const (
	wmLButtonUp     = 0x0202
	wmRButtonUp     = 0x0205
	wmLButtonDblClk = 0x0203
	wmContextMenu   = 0x007B
	wmNull          = 0x0000
	wmCommand       = 0x0111
	wmDestroy       = 0x0002
	wmSettingChange = 0x001A
)

// TrackPopupMenu flags.
const (
	tpmLeftAlign   = 0x0000
	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	tpmNoNotify    = 0x0080
)

// Menu item flags for AppendMenuW.
const (
	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfPopup     = 0x00000010
	mfChecked   = 0x00000008
	mfGrayed    = 0x00000001
)

// SetMenuItemInfoW fMask flags.
const (
	miimState  = 0x00000001
	miimString = 0x00000040
	miimBitmap = 0x00000080
	miimFType  = 0x00000100
)

// GDI DIB constants.
const (
	biRGB        = 0
	dibRGBColors = 0
)

// Menu item fType flags.
const (
	mftRadioCheck = 0x00000200
)

// SetMenuItemInfoW fState flags.
const (
	mfsChecked  = 0x00000008
	mfsDisabled = 0x00000003
)

// ChangeWindowMessageFilterEx constants (Windows 7+, UIPI).
const (
	msgfltAllow = 1
)

// CreateIconFromResourceEx flags.
const (
	lrDefaultColor = 0x00000000
	lrDefaultSize  = 0x00000040
)

// System tray icon dimensions.
const (
	smCXSmIcon = 49 // SM_CXSMICON
	smCYSmIcon = 50 // SM_CYSMICON
)

// Win32 DLL and procedure handles.
var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")

	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")

	procDefWindowProcW              = user32.NewProc("DefWindowProcW")
	procSetForegroundWindow         = user32.NewProc("SetForegroundWindow")
	procTrackPopupMenu              = user32.NewProc("TrackPopupMenu")
	procPostMessageW                = user32.NewProc("PostMessageW")
	procCreatePopupMenu             = user32.NewProc("CreatePopupMenu")
	procAppendMenuW                 = user32.NewProc("AppendMenuW")
	procDestroyMenu                 = user32.NewProc("DestroyMenu")
	procRegisterWindowMessageW      = user32.NewProc("RegisterWindowMessageW")
	procGetCursorPos                = user32.NewProc("GetCursorPos")
	procGetModuleHandleW            = kernel32.NewProc("GetModuleHandleW")
	procCreateIconFromResourceEx    = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon                 = user32.NewProc("DestroyIcon")
	procGetSystemMetrics            = user32.NewProc("GetSystemMetrics")
	procChangeWindowMessageFilterEx = user32.NewProc("ChangeWindowMessageFilterEx")
	procGetMessageW                 = user32.NewProc("GetMessageW")
	procTranslateMessage            = user32.NewProc("TranslateMessage")
	procDispatchMessageW            = user32.NewProc("DispatchMessageW")
	procShellNotifyIconGetRect      = shell32.NewProc("Shell_NotifyIconGetRect")
	procSetMenuItemInfoW            = user32.NewProc("SetMenuItemInfoW")
	procPostQuitMessage             = user32.NewProc("PostQuitMessage")
	procCreateDIBSection            = gdi32.NewProc("CreateDIBSection")
	procDeleteObject                = gdi32.NewProc("DeleteObject")
)

// bitmapInfoHeader is the 40-byte Win32 BITMAPINFOHEADER structure.
type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

// menuItemInfoW is the Win32 MENUITEMINFOW structure for SetMenuItemInfoW.
type menuItemInfoW struct {
	cbSize        uint32
	fMask         uint32
	fType         uint32
	fState        uint32
	wID           uint32
	hSubMenu      uintptr
	hbmpChecked   uintptr
	hbmpUnchecked uintptr
	dwItemData    uintptr
	// dwTypeData is a typed pointer, not a uintptr: C reads it through the
	// struct, outside the //go:uintptrescapes argument list, so only a Go
	// pointer keeps the UTF-16 string alive during the call.
	dwTypeData *uint16
	cch        uint32
	hbmpItem   uintptr
}

// msg is the Win32 MSG structure for the message loop.
type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

// notifyIconData is the Win32 NOTIFYICONDATAW structure (Shell32 v6.0, Vista+).
// The struct layout must match the C definition exactly for Shell_NotifyIconW.
type notifyIconData struct {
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
	uVersion         uint32 // union with uTimeout; NOTIFYICON_VERSION_4
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte // GUID, unused
	hBalloonIcon     uintptr
}

// wndClassExW is the Win32 WNDCLASSEXW structure.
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

// point is the Win32 POINT structure.
type point struct {
	x, y int32
}

// rect is the Win32 RECT structure.
type rect struct {
	left, top, right, bottom int32
}

// notifyIconIdentifier is the NOTIFYICONIDENTIFIER structure
// for Shell_NotifyIconGetRect (Windows 7+).
type notifyIconIdentifier struct {
	cbSize   uint32
	hWnd     uintptr
	uID      uint32
	guidItem [16]byte // GUID, unused (zero)
}

// trayRegistry maps HWND to tray instance for wndProc routing.
// Multiple tray icons each have their own hidden window.
var (
	trayMu       sync.RWMutex
	trayRegistry = make(map[uintptr]*win32Tray)
)

// classRegistered tracks whether the window class has been registered.
var (
	classOnce        sync.Once
	errClassRegister error
)

// taskbarCreatedMsg is the registered "TaskbarCreated" message ID.
// When explorer.exe crashes and restarts, it broadcasts this message
// so tray icons can re-add themselves.
var taskbarCreatedMsg uint32

// win32Tray implements PlatformTray using Shell_NotifyIconW.
type win32Tray struct {
	hwnd       uintptr // hidden window for tray callbacks
	uid        uint32  // icon ID passed to Shell_NotifyIconW
	externalID string  // optional stable ID used to derive uid
	hicon      uintptr // current HICON handle
	visible    bool    // whether icon has been added to tray
	iconData   []byte  // stored PNG for explorer crash recovery (light mode icon)
	iconDark   []byte  // dark mode icon PNG for automatic theme switching
	tooltip    string  // stored tooltip for explorer crash recovery

	callbacks *Callbacks

	// menuMu guards the context-menu state below. It is held only for short
	// map/handle swaps, never while taking a MenuItem lock (see SetMenu), so
	// the lock order stays one-directional.
	menuMu sync.Mutex

	// Menu state and HMENU are swapped together, so the command IDs a menu
	// reports always resolve against the map that built it: the same item if it
	// is still present, otherwise nothing — never a different item.
	hmenu     uintptr      // HMENU of the current (latest) menu
	menuState *menuItemMap // command IDs for hmenu; nil when there is no menu

	// popupOpen/popupHMenu track the TrackPopupMenu call in flight on the UI
	// thread. The HMENU and its command-ID map are snapshotted when the popup
	// opens, so a SetMenu from another goroutine cannot renumber the menu the
	// user is looking at.
	popupOpen  bool
	popupHMenu uintptr

	// pendingMenu is the newest menu requested while a popup was open. It is
	// applied when the popup returns (or just before the next one opens), so
	// rebuilds stay clickable instead of being dropped as stale IDs.
	//
	// hasPending records that a SetMenu is queued. It cannot be inferred from
	// pendingMenu/pendingHMenu: SetMenu(nil) queues a null menu, which is a
	// meaningful request (remove the menu) and must not read as "nothing
	// queued" when the popup returns.
	pendingMenu     *menuItemMap
	pendingHMenu    uintptr
	hasPending      bool
	pendingDestroy  []uintptr            // HMENUs freed once the in-flight popup returns
	deferredBitmaps map[uintptr][]uintptr // HBITMAPs owned by HMENUs waiting for popup close
	destroyed       bool                 // the message window is gone; only free handles

	// trackPopup overrides the native TrackPopupMenu call in tests.
	trackPopup func(hmenu uintptr) uint32
}

// menuItemMap is the state of one built HMENU. A value is replaced as a whole
// and never mutated (except cached icon handles updated under menuMu), so a
// described menu is always self-consistent.
type menuItemMap struct {
	hmenu   uintptr
	cmd     map[uint32]*MenuItem // command ID (= stable MenuItem.ID()) -> item
	owners  map[uint32]uintptr   // MenuItem.ID() -> owning HMENU handle
	pos     map[uint32]uint32    // MenuItem.ID() -> position within owning HMENU
	bitmaps map[uint32]uintptr   // MenuItem.ID() -> owned HBITMAP for hbmpItem
	icons   map[uint32][]byte    // MenuItem.ID() -> PNG bytes currently loaded into bitmaps
}

// deleteBitmap releases a Win32 HBITMAP handle if non-zero.
func deleteBitmap(hbmp uintptr) {
	if hbmp == 0 {
		return
	}
	if ret, _, _ := procDeleteObject.Call(hbmp); ret == 0 {
		slog.Warn("systray: DeleteObject failed for menu item HBITMAP")
	}
}

// freeMenuBitmaps releases every HBITMAP owned by state.
func freeMenuBitmaps(state *menuItemMap) {
	if state == nil || len(state.bitmaps) == 0 {
		return
	}
	for id, hbmp := range state.bitmaps {
		deleteBitmap(hbmp)
		delete(state.bitmaps, id)
	}
	state.icons = nil
}

// extractMenuBitmaps removes and returns all HBITMAP handles owned by state so
// they can be freed after a deferred HMENU finishes tracking.
func extractMenuBitmaps(state *menuItemMap) []uintptr {
	if state == nil || len(state.bitmaps) == 0 {
		return nil
	}
	out := make([]uintptr, 0, len(state.bitmaps))
	for id, hbmp := range state.bitmaps {
		if hbmp != 0 {
			out = append(out, hbmp)
		}
		delete(state.bitmaps, id)
	}
	state.icons = nil
	return out
}

func (t *win32Tray) deferBitmapsLocked(hmenu uintptr, state *menuItemMap) {
	if hmenu == 0 {
		freeMenuBitmaps(state)
		return
	}
	handles := extractMenuBitmaps(state)
	if len(handles) == 0 {
		return
	}
	if t.deferredBitmaps == nil {
		t.deferredBitmaps = make(map[uintptr][]uintptr)
	}
	t.deferredBitmaps[hmenu] = append(t.deferredBitmaps[hmenu], handles...)
}

func (t *win32Tray) freeDeferredBitmapsLocked(hmenu uintptr) {
	handles := t.deferredBitmaps[hmenu]
	if len(handles) == 0 {
		return
	}
	delete(t.deferredBitmaps, hmenu)
	for _, hbmp := range handles {
		deleteBitmap(hbmp)
	}
}

// NewPlatformTray creates a Win32 system tray implementation.
func NewPlatformTray(callbacks *Callbacks) PlatformTray {
	return &win32Tray{callbacks: callbacks}
}

// destroyMenu frees a Win32 menu handle. A handle must not be passed here
// while TrackPopupMenu may still be tracking it (see SetMenu/showContextMenu).
func destroyMenu(hmenu uintptr) {
	if hmenu == 0 {
		return
	}
	if ret, _, _ := procDestroyMenu.Call(hmenu); ret == 0 {
		slog.Warn("systray: DestroyMenu failed during menu replacement")
	}
}

// SetExternalID sets a stable identifier used by Create to derive the Win32
// NOTIFYICONDATA.uID. Must be called before Create.
func (t *win32Tray) SetExternalID(id string) {
	t.externalID = id
}

// trayUIDFromID derives a deterministic non-zero Win32 tray uID from a stable
// string identifier. Setting the high bit keeps hashed IDs disjoint from the
// sequential NewTrayID() counter.
func trayUIDFromID(id string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return h.Sum32() | 0x80000000
}

// Create initializes the Win32 tray: registers the window class (once),
// creates a hidden window, and registers the TaskbarCreated message.
func (t *win32Tray) Create() error {
	classOnce.Do(func() {
		errClassRegister = registerTrayWindowClass()
	})
	if errClassRegister != nil {
		return fmt.Errorf("register tray window class: %w", errClassRegister)
	}

	hwnd, err := createMessageWindow(t)
	if err != nil {
		return fmt.Errorf("create message window: %w", err)
	}
	t.hwnd = hwnd

	// Derive a deterministic icon ID when an external ID is provided,
	// otherwise fall back to the per-process atomic counter.
	if t.externalID != "" {
		t.uid = trayUIDFromID(t.externalID)
	} else {
		t.uid = uint32(NewTrayID())
	}

	// Allow TaskbarCreated and WM_SETTINGCHANGE through UIPI so elevated
	// processes still receive explorer restart and theme-change broadcasts.
	if err := procChangeWindowMessageFilterEx.Find(); err == nil {
		if taskbarCreatedMsg != 0 {
			ret, _, _ := procChangeWindowMessageFilterEx.Call(
				t.hwnd,
				uintptr(taskbarCreatedMsg),
				uintptr(msgfltAllow),
				0,
			)
			if ret == 0 {
				slog.Warn("systray: ChangeWindowMessageFilterEx failed for TaskbarCreated")
			}
		}
		ret, _, _ := procChangeWindowMessageFilterEx.Call(
			t.hwnd,
			uintptr(wmSettingChange),
			uintptr(msgfltAllow),
			0,
		)
		if ret == 0 {
			slog.Warn("systray: ChangeWindowMessageFilterEx failed for WM_SETTINGCHANGE")
		}
	}

	return nil
}

// registerTrayWindowClass registers the window class used by all tray
// hidden windows. Called once via sync.Once.
func registerTrayWindowClass() error {
	// Register TaskbarCreated for explorer crash recovery.
	msgName, err := windows.UTF16PtrFromString("TaskbarCreated")
	if err != nil {
		return fmt.Errorf("utf16 TaskbarCreated: %w", err)
	}
	ret, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(msgName)))
	if ret != 0 {
		taskbarCreatedMsg = uint32(ret)
	}

	className, err := windows.UTF16PtrFromString("GoGPUSystrayMsg")
	if err != nil {
		return fmt.Errorf("utf16 class name: %w", err)
	}

	hinstance, _, _ := procGetModuleHandleW.Call(0)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hinstance,
		lpszClassName: className,
	}

	ret, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if ret == 0 {
		return fmt.Errorf("RegisterClassExW failed for GoGPUSystrayMsg")
	}

	return nil
}

// createMessageWindow creates a hidden top-level window for tray callbacks
// and registers the tray instance in the global registry.
//
// The window is a never-shown top-level window rather than a message-only
// (HWND_MESSAGE) window because message-only windows do not receive broadcast
// messages, such as WM_SETTINGCHANGE ("ImmersiveColorSet") for theme changes
// and TaskbarCreated for explorer.exe restarts.
func createMessageWindow(t *win32Tray) (uintptr, error) {
	className, err := windows.UTF16PtrFromString("GoGPUSystrayMsg")
	if err != nil {
		return 0, fmt.Errorf("utf16 class name: %w", err)
	}

	hinstance, _, _ := procGetModuleHandleW.Call(0)

	hwnd, _, _ := procCreateWindowExW.Call(
		0,                                  // dwExStyle
		uintptr(unsafe.Pointer(className)), // lpClassName
		0,                                  // lpWindowName (none needed)
		0,                                  // dwStyle
		0, 0, 0, 0,                         // x, y, w, h
		0,         // hWndParent (top-level; dwStyle has no WS_VISIBLE)
		0,         // hMenu
		hinstance, // hInstance
		0,         // lpParam
	)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowExW failed for hidden tray window")
	}

	trayMu.Lock()
	trayRegistry[hwnd] = t
	trayMu.Unlock()

	return hwnd, nil
}

// SetIcon converts PNG bytes to HICON and updates the tray icon.
// This sets the light mode (default) icon. If a dark mode icon is also set,
// the tray automatically switches between them based on the system theme.
func (t *win32Tray) SetIcon(png []byte) error {
	if len(png) == 0 {
		return fmt.Errorf("empty icon data")
	}

	// Store PNG for explorer crash recovery and theme switching.
	t.iconData = png

	// Keep showing the dark mode icon if it applies, so that updating the
	// light icon while in dark mode does not replace the visible icon.
	return t.applyIcon(t.themeIcon())
}

// SetDarkModeIcon sets an alternative icon displayed when Windows is in dark mode.
// If the system is currently in dark mode and the tray is visible, the icon
// switches immediately.
func (t *win32Tray) SetDarkModeIcon(png []byte) error {
	t.iconDark = png

	// If currently in dark mode and visible, switch immediately.
	if t.visible && len(png) > 0 && isSystemDarkMode() {
		return t.applyIcon(png)
	}

	return nil
}

// applyIcon converts PNG bytes to HICON and sets it as the current tray icon.
// Reused by SetIcon, SetDarkModeIcon, and theme switching logic.
func (t *win32Tray) applyIcon(png []byte) error {
	if len(png) == 0 {
		return fmt.Errorf("empty icon data")
	}

	hicon, err := pngToHICON(png)
	if err != nil {
		return fmt.Errorf("convert PNG to HICON: %w", err)
	}

	// Destroy previous icon if any.
	if t.hicon != 0 {
		if ret, _, _ := procDestroyIcon.Call(t.hicon); ret == 0 {
			slog.Warn("systray: DestroyIcon failed during icon replacement")
		}
	}
	t.hicon = hicon

	// If already visible, update the icon in the tray.
	if t.visible {
		return t.modifyIcon()
	}

	return nil
}

// SetTooltip sets the hover tooltip text.
func (t *win32Tray) SetTooltip(text string) error {
	t.tooltip = text

	if t.visible {
		return t.modifyIcon()
	}

	return nil
}

// SetMenu builds the native Win32 menu for menu and makes it current.
//
// The new native menu is built before taking menuMu: building calls
// MenuItem.snapshot(), which takes each item's lock. Keeping the two lock
// domains one-directional (menuMu never held while taking an item lock) avoids
// any lock-order dependency with the MenuItem setters.
//
// Command IDs are the stable MenuItem IDs (see populateMenu), so a command ID
// can only ever resolve to the item that carries it. If a popup is currently
// displayed, the new menu is queued and applied when that popup returns: the
// menu the user is interacting with keeps its own command IDs and stays
// clickable, and a stale click can never reach a different item.
func (t *win32Tray) SetMenu(menu *Menu) error {
	var newState *menuItemMap
	var newHMenu uintptr

	if menu != nil && len(menu.Items) > 0 {
		state := &menuItemMap{
			cmd:    make(map[uint32]*MenuItem),
			owners: make(map[uint32]uintptr),
			pos:    make(map[uint32]uint32),
		}
		hmenu, err := t.buildHMENU(menu, state)
		if err != nil {
			return fmt.Errorf("build HMENU: %w", err)
		}
		state.hmenu = hmenu
		newState, newHMenu = state, hmenu
	}

	t.menuMu.Lock()
	if t.destroyed {
		// WM_DESTROY already ran, so nothing here can ever be displayed or
		// freed: the destroy path has cleared the menu state and will not run
		// again. Drop what was built instead of leaking it.
		t.menuMu.Unlock()
		destroyMenu(newHMenu)
		freeMenuBitmaps(newState)
		return nil
	}
	if t.popupOpen || t.hasPending {
		// A popup is being tracked: publishing this menu now would renumber the
		// command IDs of the menu on screen. Queue it instead.
		t.retirePendingMenuLocked()
		t.pendingMenu, t.pendingHMenu, t.hasPending = newState, newHMenu, true
		t.menuMu.Unlock()
		return nil
	}
	t.publishMenuLocked(newState, newHMenu)
	t.menuMu.Unlock()

	return nil
}

// publishMenuLocked makes menu the current menu, destroying whatever it
// replaces. A popup that is already tracking the replaced menu keeps using the
// snapshot it took when it opened. Caller must hold menuMu.
func (t *win32Tray) publishMenuLocked(menu *menuItemMap, hmenu uintptr) {
	oldState := t.menuState
	oldHMenu := t.hmenu
	t.menuState, t.hmenu = menu, hmenu
	t.retireHMenuLocked(oldState, oldHMenu)
}

// retireHMenuLocked frees an HMENU that is no longer displayed. If a popup is
// still tracking it, destruction is deferred until the popup returns;
// destroying a menu that TrackPopupMenu is tracking is undefined behavior.
//
// The deferred path is defensive: SetMenu queues instead of publishing while a
// popup is open, so in the normal flow it is unreachable and only a re-entrant
// showContextMenu can get here.
// Caller must hold menuMu.
func (t *win32Tray) retireHMenuLocked(state *menuItemMap, hmenu uintptr) {
	if hmenu == 0 {
		freeMenuBitmaps(state)
		return
	}
	if t.popupOpen {
		t.pendingDestroy = append(t.pendingDestroy, hmenu)
		t.deferBitmapsLocked(hmenu, state)
		return
	}
	destroyMenu(hmenu)
	freeMenuBitmaps(state)
	t.freeDeferredBitmapsLocked(hmenu)
}

// retirePendingMenuLocked drops a queued menu that a newer one supersedes.
// Caller must hold menuMu.
func (t *win32Tray) retirePendingMenuLocked() {
	state := t.pendingMenu
	hmenu := t.pendingHMenu
	t.pendingMenu, t.pendingHMenu, t.hasPending = nil, 0, false
	if hmenu != 0 && hmenu != t.popupHMenu {
		destroyMenu(hmenu)
		freeMenuBitmaps(state)
		t.freeDeferredBitmapsLocked(hmenu)
	} else if hmenu == t.popupHMenu {
		t.deferBitmapsLocked(hmenu, state)
	}
}

// takePendingMenuLocked removes the queued menu, which may be null (a queued
// SetMenu(nil)). The returned flag reports whether anything was queued at all.
// Caller must hold menuMu.
func (t *win32Tray) takePendingMenuLocked() (*menuItemMap, uintptr, bool) {
	menu, hmenu, queued := t.pendingMenu, t.pendingHMenu, t.hasPending
	t.pendingMenu, t.pendingHMenu, t.hasPending = nil, 0, false
	return menu, hmenu, queued
}

// applyPendingMenuLocked publishes the newest queued menu. Caller must hold
// menuMu.
func (t *win32Tray) applyPendingMenuLocked() {
	menu, hmenu, queued := t.takePendingMenuLocked()
	if !queued {
		return
	}
	t.publishMenuLocked(menu, hmenu)
}

// finalizePopupLocked ends the popup snapshot taken by showContextMenu: any
// menu queued while the popup was open becomes current, and every HMENU that
// had to outlive the tracked popup is freed. Caller must hold menuMu and be the
// thread that owned the popup.
func (t *win32Tray) finalizePopupLocked() {
	t.popupOpen = false
	popupHMenu := t.popupHMenu
	t.popupHMenu = 0
	deferred := t.pendingDestroy
	t.pendingDestroy = nil

	// The queued menu (if any) supersedes the one the popup displayed. A queued
	// SetMenu(nil) is a real request to remove the menu, so the queue is read
	// through hasPending, not from the handle being non-zero.
	menu, hmenu, queued := t.takePendingMenuLocked()

	// The message window is gone: nothing tracks the popup any more now that
	// TrackPopupMenu has returned, so every handle can be freed.
	if t.destroyed {
		for _, h := range deferred {
			if h != 0 && h != popupHMenu && h != hmenu {
				destroyMenu(h)
				t.freeDeferredBitmapsLocked(h)
			}
		}
		if hmenu != popupHMenu {
			destroyMenu(hmenu)
			freeMenuBitmaps(menu)
			t.freeDeferredBitmapsLocked(hmenu)
		}
		destroyMenu(popupHMenu)
		if hmenu == popupHMenu {
			freeMenuBitmaps(menu)
		}
		t.freeDeferredBitmapsLocked(popupHMenu)
		return
	}

	if !queued {
		// Nothing was queued: keep whatever the popup displayed. Menus that only
		// the popup kept alive are still released here — they cannot be reached
		// any more now that TrackPopupMenu has returned.
		for _, h := range deferred {
			if h != 0 && h != popupHMenu && h != t.hmenu {
				destroyMenu(h)
				t.freeDeferredBitmapsLocked(h)
			}
		}
		if popupHMenu != 0 && popupHMenu != t.hmenu {
			destroyMenu(popupHMenu)
			t.freeDeferredBitmapsLocked(popupHMenu)
		}
		return
	}

	var stale []uintptr
	for _, h := range deferred {
		if h != 0 && h != popupHMenu && h != hmenu {
			stale = append(stale, h)
		}
	}
	if t.hmenu != popupHMenu && t.hmenu != hmenu {
		stale = append(stale, t.hmenu)
		t.deferBitmapsLocked(t.hmenu, t.menuState)
	}
	if popupHMenu != 0 && popupHMenu != hmenu {
		stale = append(stale, popupHMenu)
	}

	t.menuState, t.hmenu = menu, hmenu
	for _, h := range stale {
		destroyMenu(h)
		t.freeDeferredBitmapsLocked(h)
	}
}

// ShowNotification displays a balloon notification from the tray icon.
// Uses Shell_NotifyIconW with NIM_MODIFY and NIF_INFO flag.
// Title is limited to 63 characters, message to 255 characters (Win32 limits).
func (t *win32Tray) ShowNotification(title, message string) error {
	if !t.visible {
		return fmt.Errorf("tray icon not visible, call Show() first")
	}

	nid := notifyIconData{
		cbSize:      uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:        t.hwnd,
		uID:         t.uid,
		uFlags:      nifInfo,
		dwInfoFlags: niifInfo,
	}

	// Copy title to szInfoTitle (max 63 chars + null terminator).
	if title != "" {
		titleUTF16, err := windows.UTF16FromString(title)
		if err == nil {
			maxLen := len(nid.szInfoTitle) - 1
			if len(titleUTF16) > maxLen {
				titleUTF16 = titleUTF16[:maxLen]
			}
			copy(nid.szInfoTitle[:], titleUTF16)
		}
	}

	// Copy message to szInfo (max 255 chars + null terminator).
	if message != "" {
		msgUTF16, err := windows.UTF16FromString(message)
		if err == nil {
			maxLen := len(nid.szInfo) - 1
			if len(msgUTF16) > maxLen {
				msgUTF16 = msgUTF16[:maxLen]
			}
			copy(nid.szInfo[:], msgUTF16)
		}
	}

	ret, _, _ := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	if ret == 0 {
		return fmt.Errorf("Shell_NotifyIconW NIM_MODIFY (notification) failed")
	}

	return nil
}

// Show adds the icon to the system tray notification area.
// If a dark mode icon is set, the initial icon is chosen based on the
// current system theme (dark or light).
func (t *win32Tray) Show() error {
	if t.visible {
		return nil
	}

	nid := t.makeNID()

	ret, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if ret == 0 {
		return fmt.Errorf("Shell_NotifyIconW NIM_ADD failed")
	}

	// Set NOTIFYICON_VERSION_4 for proper event behavior.
	nid.uVersion = notifyIconVersion4
	ret, _, _ = procShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&nid)))
	if ret == 0 {
		slog.Warn("Shell_NotifyIconW NIM_SETVERSION failed, falling back to legacy behavior")
	}

	t.visible = true

	// Apply the correct icon for the current system theme.
	// This handles the case where dark mode icon was set before Show().
	t.updateIconForTheme()

	return nil
}

// Hide removes the icon from the tray without destroying the window.
func (t *win32Tray) Hide() error {
	if !t.visible {
		return nil
	}

	nid := notifyIconData{
		cbSize: uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:   t.hwnd,
		uID:    t.uid,
	}

	ret, _, _ := procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	if ret == 0 {
		return fmt.Errorf("Shell_NotifyIconW NIM_DELETE failed")
	}

	t.visible = false
	return nil
}

// Bounds returns the tray icon's screen rectangle (x, y, width, height).
// Uses Shell_NotifyIconGetRect (Windows 7+). Returns (0,0,0,0) if the
// function is unavailable or the icon position cannot be determined.
func (t *win32Tray) Bounds() (int, int, int, int) {
	if !t.visible {
		return 0, 0, 0, 0
	}

	// Shell_NotifyIconGetRect may not exist on older systems.
	if err := procShellNotifyIconGetRect.Find(); err != nil {
		return 0, 0, 0, 0
	}

	nii := notifyIconIdentifier{
		cbSize: uint32(unsafe.Sizeof(notifyIconIdentifier{})),
		hWnd:   t.hwnd,
		uID:    t.uid,
	}

	var r rect
	ret, _, _ := procShellNotifyIconGetRect.Call(
		uintptr(unsafe.Pointer(&nii)),
		uintptr(unsafe.Pointer(&r)),
	)
	// Shell_NotifyIconGetRect returns S_OK (0) on success.
	if ret != 0 {
		return 0, 0, 0, 0
	}

	return int(r.left), int(r.top), int(r.right - r.left), int(r.bottom - r.top)
}

// Run blocks the calling goroutine, pumping the Win32 message loop.
// Returns when PostQuitMessage is called after the last tray is destroyed.
// All enterprise references (Qt6, getlantern/systray, fyne-io/systray)
// use GetMessage — 0% CPU when idle, correct WM_QUIT semantics.
func (t *win32Tray) Run() error {
	var m msg
	for {
		ret, _, err := procGetMessageW.Call(
			uintptr(unsafe.Pointer(&m)), 0, 0, 0,
		)
		switch int32(ret) {
		case -1:
			return fmt.Errorf("GetMessage failed: %w", err)
		case 0:
			return nil
		default:
			_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}

// Destroy removes the tray icon, destroys the window, and frees resources.
// Safe to call from any goroutine — uses PostMessage to dispatch to the
// window's thread where DestroyWindow is called via WM_DESTROY handler.
func (t *win32Tray) Destroy() {
	// Remove icon from tray.
	if t.visible {
		if err := t.Hide(); err != nil {
			slog.Warn("systray: Hide during Destroy failed", "err", err)
		}
	}

	// Post WM_CLOSE to the window. This is thread-safe (PostMessage works from
	// any thread). DefWindowProc handles WM_CLOSE by calling DestroyWindow on
	// the correct thread. The final tray's WM_DESTROY posts WM_QUIT so Run exits.
	if t.hwnd != 0 {
		ret, _, _ := procPostMessageW.Call(t.hwnd, 0x0010, 0, 0) // WM_CLOSE = 0x0010
		if ret == 0 {
			slog.Warn("systray: PostMessage WM_CLOSE failed during Destroy")
		}
	}
	// Registry cleanup, HICON/HMENU free in WM_DESTROY handler (correct thread).
}

// makeNID builds a NOTIFYICONDATAW with current state.
func (t *win32Tray) makeNID() notifyIconData {
	nid := notifyIconData{
		cbSize:           uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:             t.hwnd,
		uID:              t.uid,
		uFlags:           nifMessage | nifIcon | nifTip | nifShowTip,
		uCallbackMessage: uint32(wmTrayCallback),
		hIcon:            t.hicon,
	}

	// Copy tooltip (UTF-16, max 127 chars + null terminator).
	if t.tooltip != "" {
		tip, err := windows.UTF16FromString(t.tooltip)
		if err == nil {
			maxLen := len(nid.szTip) - 1 // reserve space for null terminator
			if len(tip) > maxLen {
				tip = tip[:maxLen]
			}
			copy(nid.szTip[:], tip)
		}
	}

	return nid
}

// modifyIcon sends NIM_MODIFY to update the icon/tooltip in the tray.
func (t *win32Tray) modifyIcon() error {
	nid := t.makeNID()

	ret, _, _ := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	if ret == 0 {
		return fmt.Errorf("Shell_NotifyIconW NIM_MODIFY failed")
	}

	return nil
}

// reAddIcon re-creates the tray icon after explorer.exe crash/restart.
// Selects the correct icon (dark or light) based on the current theme.
func (t *win32Tray) reAddIcon() {
	if !t.visible {
		return
	}

	// Re-create HICON from the theme-appropriate stored PNG.
	if t.hicon == 0 {
		iconPNG := t.themeIcon()
		if len(iconPNG) == 0 {
			return
		}
		hicon, err := pngToHICON(iconPNG)
		if err != nil {
			slog.Warn("systray: re-create HICON after explorer restart failed", "err", err)
			return
		}
		t.hicon = hicon
	}

	// Force visible=false so Show() will NIM_ADD again.
	t.visible = false
	if err := t.Show(); err != nil {
		slog.Warn("systray: re-add icon after explorer restart failed", "err", err)
	}
}

// --- Menu construction ---

// buildHMENU creates a Win32 HMENU from the internal Menu structure, recording
// the state needed to dispatch and update its items.
// Command IDs are the stable MenuItem IDs, so they are unique across all
// submenus and never reused for a different item.
func (t *win32Tray) buildHMENU(menu *Menu, state *menuItemMap) (uintptr, error) {
	hmenu, _, _ := procCreatePopupMenu.Call()
	if hmenu == 0 {
		return 0, fmt.Errorf("CreatePopupMenu failed")
	}

	if err := t.populateMenu(hmenu, menu, state); err != nil {
		destroyMenu(hmenu)
		freeMenuBitmaps(state)
		return 0, err
	}

	return hmenu, nil
}

// populateMenu recursively adds items to an HMENU.
// Each non-separator, non-submenu item is appended with its stable
// MenuItem.ID() as the command ID, so submenus dispatch correctly and a stale
// ID can never alias a different item.
func (t *win32Tray) populateMenu(hmenu uintptr, menu *Menu, state *menuItemMap) error {
	pos := 0
	for i, item := range menu.Items {
		snapshot := item.snapshot()
		switch snapshot.itemType {
		case MenuItemSeparator:
			ret, _, _ := procAppendMenuW.Call(
				hmenu,
				uintptr(mfSeparator),
				0,
				0,
			)
			if ret == 0 {
				return fmt.Errorf("AppendMenuW separator failed at index %d", i)
			}
			pos++

		case MenuItemSubmenu:
			if item.Submenu == nil {
				continue
			}
			subHMenu, err := t.buildHMENU(item.Submenu, state)
			if err != nil {
				return fmt.Errorf("build submenu %q: %w", snapshot.label, err)
			}
			label, err := windows.UTF16PtrFromString(snapshot.label)
			if err != nil {
				destroyMenu(subHMenu)
				return fmt.Errorf("utf16 submenu label %q: %w", snapshot.label, err)
			}
			flags := uintptr(mfString | mfPopup)
			if snapshot.disabled {
				flags |= mfGrayed
			}
			ret, _, _ := procAppendMenuW.Call(
				hmenu,
				flags,
				subHMenu,
				uintptr(unsafe.Pointer(label)),
			)
			if ret == 0 {
				destroyMenu(subHMenu)
				return fmt.Errorf("AppendMenuW submenu %q failed", snapshot.label)
			}

			// MF_POPUP items carry the submenu HMENU in the ID slot instead of
			// a command ID, so SetMenuItemInfoW cannot find them by ID. Record
			// the owning HMENU and position for fByPosition-based updates.
			state.owners[item.ID()] = hmenu
			state.pos[item.ID()] = uint32(pos)
			if len(snapshot.icon) > 0 {
				t.applyItemIcon(hmenu, uintptr(pos), 1, item.ID(), snapshot.icon, state)
			}
			pos++

		default: // MenuItemNormal, MenuItemCheckbox, MenuItemRadio
			label, err := windows.UTF16PtrFromString(snapshot.label)
			if err != nil {
				return fmt.Errorf("utf16 menu label %q: %w", snapshot.label, err)
			}
			flags := uintptr(mfString)
			if snapshot.checked {
				flags |= mfChecked
			}
			if snapshot.disabled {
				flags |= mfGrayed
			}
			cmdID := item.ID()
			ret, _, _ := procAppendMenuW.Call(
				hmenu,
				flags,
				uintptr(cmdID),
				uintptr(unsafe.Pointer(label)),
			)
			if ret == 0 {
				return fmt.Errorf("AppendMenuW item %q failed", snapshot.label)
			}
			if snapshot.itemType == MenuItemRadio {
				mii := menuItemInfoW{
					cbSize: uint32(unsafe.Sizeof(menuItemInfoW{})),
					fMask:  miimFType,
					fType:  mftRadioCheck,
				}
				// Best-effort radio bullet style; item remains functional as checked if unsupported.
				_, _, _ = procSetMenuItemInfoW.Call(hmenu, uintptr(cmdID), 0, uintptr(unsafe.Pointer(&mii)))
			}
			state.owners[item.ID()] = hmenu
			state.cmd[cmdID] = item
			if len(snapshot.icon) > 0 {
				t.applyItemIcon(hmenu, uintptr(cmdID), 0, item.ID(), snapshot.icon, state)
			}
			pos++
		}
	}
	return nil
}

// UpdateItem updates a single menu item's native properties in-place via SetMenuItemInfoW.
// Uses the per-item HMENU handle to correctly update items in submenus.
// Submenu containers (MF_POPUP items) carry their submenu HMENU in the ID slot
// instead of a command ID, so they are resolved by position (fByPosition=TRUE).
func (t *win32Tray) UpdateItem(item *MenuItem) error {
	return t.updateItem(item.snapshot())
}

func (t *win32Tray) updateItem(item menuItemSnapshot) error {
	// Hold menuMu across the native calls so a concurrent SetMenu cannot swap
	// and free the owning HMENU underneath us.
	t.menuMu.Lock()
	defer t.menuMu.Unlock()

	// The item can belong to the menu on screen and to a menu queued behind an
	// open popup at the same time, so both are updated. The queued menu is not
	// on screen yet; applying the change to it now is what keeps it from being
	// published with the state it was built from.
	var firstErr error
	for _, state := range [2]*menuItemMap{t.menuState, t.pendingMenu} {
		if state == nil {
			continue
		}
		if err := t.updateItemInMenu(state, item); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}

// updateItemInMenu applies a snapshot to the item's entry in one built menu, if
// that menu owns the item. Caller must hold menuMu.
func (t *win32Tray) updateItemInMenu(state *menuItemMap, item menuItemSnapshot) error {
	hmenu, ok := state.owners[item.id]
	if !ok || hmenu == 0 {
		return nil
	}

	var uItem uintptr
	byPosition := false
	if pos, isContainer := state.pos[item.id]; isContainer {
		uItem = uintptr(pos)
		byPosition = true
	} else {
		// Command ID is the stable MenuItem ID (see populateMenu).
		uItem = uintptr(item.id)
	}

	label, err := windows.UTF16PtrFromString(item.label)
	if err != nil {
		return fmt.Errorf("utf16 label %q: %w", item.label, err)
	}

	var fState uint32
	if item.checked {
		fState |= mfsChecked
	}
	if item.disabled {
		fState |= mfsDisabled
	}

	mii := menuItemInfoW{
		cbSize:     uint32(unsafe.Sizeof(menuItemInfoW{})),
		fMask:      miimString | miimState,
		fState:     fState,
		dwTypeData: label,
	}

	fByPosition := uintptr(0)
	if byPosition {
		fByPosition = 1
	}
	ret, _, _ := procSetMenuItemInfoW.Call(hmenu, uItem, fByPosition, uintptr(unsafe.Pointer(&mii)))
	if ret == 0 {
		return fmt.Errorf("SetMenuItemInfoW failed for item %q", item.label)
	}

	if !bytes.Equal(state.icons[item.id], item.icon) {
		t.applyItemIcon(hmenu, uItem, fByPosition, item.id, item.icon, state)
	}

	return nil
}

// applyItemIcon converts pngBytes into a premultiplied 32-bit BGRA HBITMAP and
// attaches it to the menu item via MIIM_BITMAP. Best-effort: decode/GDI errors
// are logged and leave the previous bitmap untouched. Caller must hold menuMu
// for already-published menus.
func (t *win32Tray) applyItemIcon(hmenu, uItem, fByPosition uintptr, itemID uint32, pngBytes []byte, state *menuItemMap) {
	var newHbmp uintptr
	if len(pngBytes) > 0 {
		hbmp, err := pngToHBITMAP(pngBytes)
		if err != nil {
			slog.Warn("systray: menu item icon decode failed", "id", itemID, "err", err)
			return
		}
		newHbmp = hbmp
	}

	mii := menuItemInfoW{
		cbSize:   uint32(unsafe.Sizeof(menuItemInfoW{})),
		fMask:    miimBitmap,
		hbmpItem: newHbmp,
	}
	ret, _, _ := procSetMenuItemInfoW.Call(hmenu, uItem, fByPosition, uintptr(unsafe.Pointer(&mii)))
	if ret == 0 {
		deleteBitmap(newHbmp)
		slog.Warn("systray: SetMenuItemInfoW MIIM_BITMAP failed", "id", itemID)
		return
	}

	if state == nil {
		deleteBitmap(newHbmp)
		return
	}
	if old := state.bitmaps[itemID]; old != 0 {
		deleteBitmap(old)
	}
	if newHbmp != 0 {
		if state.bitmaps == nil {
			state.bitmaps = make(map[uint32]uintptr)
		}
		if state.icons == nil {
			state.icons = make(map[uint32][]byte)
		}
		state.bitmaps[itemID] = newHbmp
		state.icons[itemID] = append([]byte(nil), pngBytes...)
	} else {
		delete(state.bitmaps, itemID)
		delete(state.icons, itemID)
	}
}

// --- Window procedure ---

// trayWndProc handles messages for the hidden tray windows.
func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	// Look up the tray instance for this HWND.
	trayMu.RLock()
	t, ok := trayRegistry[hwnd]
	trayMu.RUnlock()

	if !ok {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}

	// Handle TaskbarCreated (explorer.exe restart).
	if taskbarCreatedMsg != 0 && msg == taskbarCreatedMsg {
		t.reAddIcon()
		return 0
	}

	switch msg {
	case wmTrayCallback:
		return t.handleTrayMessage(lParam)

	case wmCommand:
		// Menu item selected via WM_COMMAND (non-TPM_RETURNCMD path).
		// We use TPM_RETURNCMD, so this is a fallback.
		return 0

	case wmSettingChange:
		// Windows broadcasts WM_SETTINGCHANGE with lParam pointing to the
		// UTF-16 string "ImmersiveColorSet" when the system theme changes
		// (dark/light mode toggle in Settings > Personalization > Colors).
		if isImmersiveColorSet(lParam) {
			t.updateIconForTheme()
		}
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret

	case wmDestroy:
		trayMu.Lock()
		delete(trayRegistry, hwnd)
		lastTray := shouldStopWin32MessageLoop(len(trayRegistry))
		trayMu.Unlock()
		if t.hicon != 0 {
			procDestroyIcon.Call(t.hicon)
			t.hicon = 0
		}
		t.menuMu.Lock()
		t.destroyed = true
		hMenus := []uintptr{t.hmenu, t.pendingHMenu}
		menuStates := []*menuItemMap{t.menuState, t.pendingMenu}
		t.hmenu, t.menuState = 0, nil
		t.pendingHMenu, t.pendingMenu, t.hasPending = 0, nil, false
		deferred := t.pendingDestroy
		t.pendingDestroy = nil
		// WM_DESTROY can be delivered inside TrackPopupMenu's modal loop. A menu
		// that popup is still tracking must not be destroyed here;
		// finalizePopupLocked frees it once the popup returns.
		popupHMenu := t.popupHMenu
		for i, h := range hMenus {
			if h == popupHMenu {
				t.deferBitmapsLocked(h, menuStates[i])
			} else {
				freeMenuBitmaps(menuStates[i])
				t.freeDeferredBitmapsLocked(h)
			}
		}
		for _, h := range deferred {
			if h != 0 && h != popupHMenu {
				t.freeDeferredBitmapsLocked(h)
			}
		}
		t.menuMu.Unlock()
		for _, h := range hMenus {
			if h != 0 && h != popupHMenu {
				destroyMenu(h)
			}
		}
		for _, h := range deferred {
			if h != 0 && h != popupHMenu {
				destroyMenu(h)
			}
		}
		t.hwnd = 0
		if lastTray {
			procPostQuitMessage.Call(0)
		}
		return 0

	default:
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}
}

func shouldStopWin32MessageLoop(remainingTrays int) bool {
	return remainingTrays == 0
}

// handleTrayMessage processes the tray callback message.
// With NOTIFYICON_VERSION_4, LOWORD(lParam) contains the actual event.
func (t *win32Tray) handleTrayMessage(lParam uintptr) uintptr {
	event := lParam & 0xFFFF // LOWORD

	switch event {
	case wmLButtonUp:
		if t.callbacks != nil && t.callbacks.OnClick != nil {
			t.callbacks.OnClick()
		}

	case wmLButtonDblClk:
		if t.callbacks != nil && t.callbacks.OnDoubleClick != nil {
			t.callbacks.OnDoubleClick()
		}

	case wmRButtonUp:
		if t.callbacks != nil && t.callbacks.OnRightClick != nil {
			t.callbacks.OnRightClick()
		}
		t.showContextMenu()

	case wmContextMenu:
		t.showContextMenu()
	}

	return 0
}

// showContextMenu displays the context menu at the current cursor position.
// Implements the required SetForegroundWindow + PostMessage(WM_NULL) pattern
// to ensure the menu dismisses properly when clicking outside.
//
// While TrackPopupMenu is tracking the menu, menuMu is not held (the popup is
// modal on this UI thread). The tracked HMENU and its command-ID map are
// snapshotted together under the lock, so the click that ends the popup is
// always resolved against the very menu that was displayed: it maps to the same
// item if that item is still present, or to nothing if it is not — never to a
// different item.
//
// A SetMenu arriving from another goroutine while the popup is open is queued
// and applied once the popup returns, so an in-flight rebuild cannot renumber
// the displayed menu out from under the user's click.
func (t *win32Tray) showContextMenu() {
	t.menuMu.Lock()
	// Publish the newest menu before opening: a build deferred by an earlier
	// popup takes effect now.
	t.applyPendingMenuLocked()

	hmenu := t.hmenu
	if hmenu == 0 {
		t.menuMu.Unlock()
		return
	}
	state := t.menuState
	t.popupOpen = true
	t.popupHMenu = hmenu
	t.menuMu.Unlock()

	// Notify before displaying the popup so the hook can update existing menu
	// items in place before the user sees them.
	t.callbacks.InvokeMenuOpen()

	var cmdID uint32
	if t.trackPopup != nil {
		cmdID = t.trackPopup(hmenu)
	} else {
		cmdID = t.trackPopupMenu(hmenu)
	}

	item := t.endPopup(cmdID, state)

	// Notify after the popup closes and before the clicked item's action runs,
	// matching AppKit's menuDidClose: -> action ordering on macOS.
	t.callbacks.InvokeMenuClose()

	// Dispatch outside the lock: the callback may call SetMenu/UpdateItem.
	if item != nil {
		item.InvokeClick()
	}
}

// trackPopupMenu displays hmenu modally at the cursor position and returns the
// selected command ID, or 0 if dismissed without a selection.
func (t *win32Tray) trackPopupMenu(hmenu uintptr) uint32 {
	// Get cursor position for menu placement.
	var pt point
	// GetCursorPos failure is non-fatal; menu appears at (0,0) as fallback.
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	// Required: SetForegroundWindow before TrackPopupMenu.
	// Without this, the menu won't dismiss when clicking outside.
	// Return value is non-fatal (window may already be foreground).
	_, _, _ = procSetForegroundWindow.Call(t.hwnd)

	// Show menu and wait for selection. TPM_RETURNCMD makes TrackPopupMenu
	// return the selected item ID instead of posting WM_COMMAND.
	flags := uintptr(tpmLeftAlign | tpmRightButton | tpmReturnCmd | tpmNoNotify)
	ret, _, _ := procTrackPopupMenu.Call(
		hmenu,
		flags,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		t.hwnd,
		0,
	)

	// Required: PostMessage WM_NULL after TrackPopupMenu.
	// Fixes the dismiss-on-second-click problem.
	// Return value is non-fatal.
	_, _, _ = procPostMessageW.Call(t.hwnd, wmNull, 0, 0)

	return uint32(ret)
}

// endPopup closes the popup snapshot taken by showContextMenu and returns the
// item the popup resolved to. The click is looked up in the snapshot that was
// used to display the menu, so it can never resolve to an item of a menu the
// user never saw. A menu queued by a concurrent SetMenu is published, and the
// HMENUs that had to outlive the tracked popup are freed.
func (t *win32Tray) endPopup(commandID uint32, state *menuItemMap) *MenuItem {
	t.menuMu.Lock()
	defer t.menuMu.Unlock()

	var item *MenuItem
	if commandID > 0 && state != nil {
		item = state.cmd[commandID]
	}
	t.finalizePopupLocked()
	return item
}

// --- Dark/light mode detection ---

// isSystemDarkMode checks the Windows registry to determine if the system
// is using dark mode. Returns true for dark mode, false for light mode.
// Package-level var so tests can override theme detection without mutating
// the registry.
var isSystemDarkMode = querySystemDarkMode

// querySystemDarkMode reads
// HKCU\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize\SystemUsesLightTheme.
// Returns false (light mode) if the registry key cannot be read (pre-Windows 10 1809).
func querySystemDarkMode() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`,
		registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer func() { _ = key.Close() }()

	val, _, err := key.GetIntegerValue("SystemUsesLightTheme")
	if err != nil {
		return false
	}

	// SystemUsesLightTheme: 0 = dark mode, 1 = light mode.
	return val == 0
}

// procLstrcmpiW is the Win32 lstrcmpiW function for case-insensitive
// null-terminated UTF-16 string comparison. Used to compare the
// WM_SETTINGCHANGE lParam string without unsafe.Pointer conversion.
var procLstrcmpiW = kernel32.NewProc("lstrcmpiW")

// immersiveColorSetPtr is a pre-allocated UTF-16 pointer to "ImmersiveColorSet"
// for comparison in isImmersiveColorSet.
var immersiveColorSetPtr *uint16

func init() {
	var err error
	immersiveColorSetPtr, err = windows.UTF16PtrFromString("ImmersiveColorSet")
	if err != nil {
		// This is a compile-time constant string, so this cannot fail.
		panic("systray: UTF16PtrFromString ImmersiveColorSet: " + err.Error())
	}
}

// isImmersiveColorSet checks whether the WM_SETTINGCHANGE lParam points to
// the UTF-16 string "ImmersiveColorSet", which Windows broadcasts when the
// system theme (dark/light) changes.
// Uses lstrcmpiW (kernel32) for comparison to avoid uintptr-to-unsafe.Pointer
// conversion that go vet flags.
func isImmersiveColorSet(lParam uintptr) bool {
	if lParam == 0 {
		return false
	}

	// lstrcmpiW returns 0 when strings are equal (case-insensitive).
	// Both lParam and immersiveColorSetPtr are valid null-terminated UTF-16 pointers.
	ret, _, _ := procLstrcmpiW.Call(lParam, uintptr(unsafe.Pointer(immersiveColorSetPtr)))
	return ret == 0
}

// updateIconForTheme switches the tray icon based on the current system theme.
// Uses the dark icon in dark mode (if set), otherwise the light (default) icon.
func (t *win32Tray) updateIconForTheme() {
	iconPNG := t.themeIcon()
	if len(iconPNG) == 0 {
		return
	}

	if err := t.applyIcon(iconPNG); err != nil {
		slog.Warn("systray: theme icon switch failed", "dark", isSystemDarkMode(), "err", err)
	}
}

// themeIcon returns the appropriate icon PNG for the current system theme.
// Returns the dark icon if dark mode is active and a dark icon is set,
// otherwise the light (default) icon.
func (t *win32Tray) themeIcon() []byte {
	if isSystemDarkMode() && len(t.iconDark) > 0 {
		return t.iconDark
	}
	return t.iconData
}

// --- PNG to HICON conversion ---

// pngToHICON converts raw PNG bytes to a Win32 HICON handle.
// Uses CreateIconFromResourceEx which accepts PNG directly on Vista+.
func pngToHICON(png []byte) (uintptr, error) {
	if len(png) == 0 {
		return 0, fmt.Errorf("empty PNG data")
	}

	// Get system tray icon size.
	cxIcon, _, _ := procGetSystemMetrics.Call(uintptr(smCXSmIcon))
	cyIcon, _, _ := procGetSystemMetrics.Call(uintptr(smCYSmIcon))
	if cxIcon == 0 {
		cxIcon = 16
	}
	if cyIcon == 0 {
		cyIcon = 16
	}

	hicon, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&png[0])),
		uintptr(len(png)),
		1,              // fIcon = TRUE (icon, not cursor)
		0x00030000,     // dwVer = 0x00030000 (required)
		cxIcon,         // cxDesired
		cyIcon,         // cyDesired
		lrDefaultColor, // fuLoad
	)
	if hicon == 0 {
		return 0, fmt.Errorf("CreateIconFromResourceEx failed for %d byte PNG", len(png))
	}

	return hicon, nil
}

// --- PNG to HBITMAP conversion for menu item icons ---

// pngToHBITMAP decodes a PNG image and scales it to the system small-icon size
// as a top-down 32-bit premultiplied BGRA DIBSection suitable for MIIM_BITMAP.
func pngToHBITMAP(pngBytes []byte) (uintptr, error) {
	cx, _, _ := procGetSystemMetrics.Call(uintptr(smCXSmIcon))
	cy, _, _ := procGetSystemMetrics.Call(uintptr(smCYSmIcon))
	w, h := int(cx), int(cy)
	if w <= 0 {
		w = 16
	}
	if h <= 0 {
		h = 16
	}

	bgra, err := pngToPremultipliedBGRA(pngBytes, w, h)
	if err != nil {
		return 0, err
	}

	bmi := bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       int32(w),
		biHeight:      -int32(h), // top-down DIB
		biPlanes:      1,
		biBitCount:    32,
		biCompression: biRGB,
	}

	var bits unsafe.Pointer
	hbmp, _, _ := procCreateDIBSection.Call(
		0,
		uintptr(unsafe.Pointer(&bmi)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hbmp == 0 || bits == nil {
		return 0, fmt.Errorf("CreateDIBSection failed for %dx%d menu icon", w, h)
	}

	dst := unsafe.Slice((*byte)(bits), len(bgra))
	copy(dst, bgra)
	return hbmp, nil
}

// pngToPremultipliedBGRA decodes raw PNG bytes and resamples them into a
// width x height premultiplied BGRA buffer using bilinear/box averaging.
func pngToPremultipliedBGRA(pngBytes []byte, width, height int) ([]byte, error) {
	if len(pngBytes) == 0 {
		return nil, fmt.Errorf("empty PNG data")
	}
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("invalid target dimensions %dx%d", width, height)
	}

	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("decode PNG: %w", err)
	}
	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil, fmt.Errorf("empty source PNG bounds %dx%d", srcW, srcH)
	}

	out := make([]byte, width*height*4)
	scaleX := float64(srcW) / float64(width)
	scaleY := float64(srcH) / float64(height)

	for dy := 0; dy < height; dy++ {
		y0 := float64(dy) * scaleY
		y1 := float64(dy+1) * scaleY
		iy0 := int(math.Floor(y0))
		iy1 := int(math.Ceil(y1))
		if iy1 <= iy0 {
			iy1 = iy0 + 1
		}
		if iy1 > srcH {
			iy1 = srcH
		}

		for dx := 0; dx < width; dx++ {
			x0 := float64(dx) * scaleX
			x1 := float64(dx+1) * scaleX
			ix0 := int(math.Floor(x0))
			ix1 := int(math.Ceil(x1))
			if ix1 <= ix0 {
				ix1 = ix0 + 1
			}
			if ix1 > srcW {
				ix1 = srcW
			}

			var sumR, sumG, sumB, sumA, totalW float64
			for sy := iy0; sy < iy1; sy++ {
				wy := math.Min(float64(sy+1), y1) - math.Max(float64(sy), y0)
				if wy <= 0 {
					continue
				}
				for sx := ix0; sx < ix1; sx++ {
					wx := math.Min(float64(sx+1), x1) - math.Max(float64(sx), x0)
					if wx <= 0 {
						continue
					}
					w := wx * wy
					r, g, b, a := img.At(bounds.Min.X+sx, bounds.Min.Y+sy).RGBA()
					sumR += float64(r) * w
					sumG += float64(g) * w
					sumB += float64(b) * w
					sumA += float64(a) * w
					totalW += w
				}
			}

			if totalW == 0 {
				continue
			}
			// color.Color.RGBA() returns 16-bit alpha-premultiplied components.
			toByte := func(v float64) byte {
				n := int(math.Round((v / totalW) / 257.0))
				if n < 0 {
					return 0
				}
				if n > 255 {
					return 255
				}
				return byte(n)
			}
			a := toByte(sumA)
			r := toByte(sumR)
			g := toByte(sumG)
			b := toByte(sumB)
			if r > a {
				r = a
			}
			if g > a {
				g = a
			}
			if b > a {
				b = a
			}

			off := (dy*width + dx) * 4
			out[off+0] = b
			out[off+1] = g
			out[off+2] = r
			out[off+3] = a
		}
	}

	return out, nil
}
