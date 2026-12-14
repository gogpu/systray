package internal

import "sync"

// PlatformTray is the per-platform system tray implementation.
// Each platform (Win32, macOS, Linux) implements this interface.
type PlatformTray interface {
	Create() error
	SetIcon(png []byte) error
	SetTooltip(text string) error
	SetMenu(menu *Menu) error
	ShowNotification(title, message string) error
	Show() error
	Hide() error
	Bounds() (x, y, w, h int)
	Run() error
	Destroy()
}

// Run blocks the current goroutine, running the platform message loop.
// On Windows this pumps Win32 messages (GetMessage/DispatchMessage).
// On macOS this runs the NSApplication run loop.
// On Linux this runs the D-Bus event loop.
// Call this from the main goroutine after Show().

// MenuItemUpdater dispatches dynamic menu item updates to the native platform.
// Implemented by platform tray types that support in-place menu item updates.
type MenuItemUpdater interface {
	UpdateItem(item *MenuItem) error
}

// menuItemSnapshotUpdater is the race-free dispatch seam used by built-in
// platforms. It is deliberately private so snapshots cannot escape internal.
type menuItemSnapshotUpdater interface {
	updateItem(item menuItemSnapshot) error
}

// Callbacks holds event handlers set by the public API layer.
type Callbacks struct {
	OnClick       func()
	OnDoubleClick func()
	OnRightClick  func()

	mu          sync.Mutex
	onMenuOpen  func()
	onMenuClose func()
}

// SetOnMenuOpen replaces the root menu open callback. Safe for concurrent use
// from any goroutine. Pass nil to clear the callback.
func (c *Callbacks) SetOnMenuOpen(fn func()) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.onMenuOpen = fn
	c.mu.Unlock()
}

// SetOnMenuClose replaces the root menu close callback. Safe for concurrent use
// from any goroutine. Pass nil to clear the callback.
func (c *Callbacks) SetOnMenuClose(fn func()) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.onMenuClose = fn
	c.mu.Unlock()
}

// InvokeMenuOpen runs the registered root menu open callback synchronously on
// the caller's goroutine, if one is set. Safe for concurrent use and nil-safe.
func (c *Callbacks) InvokeMenuOpen() {
	if c == nil {
		return
	}
	c.mu.Lock()
	fn := c.onMenuOpen
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// InvokeMenuClose runs the registered root menu close callback synchronously on
// the caller's goroutine, if one is set. Safe for concurrent use and nil-safe.
func (c *Callbacks) InvokeMenuClose() {
	if c == nil {
		return
	}
	c.mu.Lock()
	fn := c.onMenuClose
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}
