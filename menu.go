package systray

import (
	"github.com/gogpu/systray/internal"
)

// MenuItemType identifies the kind of menu item.
type MenuItemType = internal.MenuItemType

const (
	MenuItemNormal    = internal.MenuItemNormal
	MenuItemCheckbox  = internal.MenuItemCheckbox
	MenuItemSeparator = internal.MenuItemSeparator
	MenuItemSubmenu   = internal.MenuItemSubmenu
	MenuItemRadio     = internal.MenuItemRadio
)

// MenuItem represents a single item in a context menu.
// Use SetLabel, SetChecked, SetDisabled, SetIcon for dynamic updates.
type MenuItem struct {
	impl *internal.MenuItem
}

// IsChecked returns the current checked state. Thread-safe.
func (item *MenuItem) IsChecked() bool {
	return item.impl.IsChecked()
}

// IsDisabled returns the current disabled state. Thread-safe.
func (item *MenuItem) IsDisabled() bool {
	return item.impl.IsDisabled()
}

// SetLabel changes the display text and updates the native menu item.
func (item *MenuItem) SetLabel(label string) {
	item.impl.SetLabel(label)
}

// SetChecked changes the checked state. For radio items, passing true also
// unchecks all other radio items sharing the same group key in the menu.
func (item *MenuItem) SetChecked(checked bool) {
	item.impl.SetChecked(checked)
}

// SetDisabled changes the enabled/disabled state.
func (item *MenuItem) SetDisabled(disabled bool) {
	item.impl.SetDisabled(disabled)
}

// SetIcon changes the menu item icon.
func (item *MenuItem) SetIcon(png []byte) {
	item.impl.SetIcon(png)
}

// SetOnClick replaces the item's click handler under the item's mutex without
// rebuilding the menu. Safe for concurrent use from any goroutine. A click
// already dispatched on the platform UI thread may still run the previous
// handler. Callbacks run synchronously on the platform UI thread (Windows
// message loop, macOS main thread, Linux D-Bus dispatch) and must not block it.
func (item *MenuItem) SetOnClick(fn func()) {
	item.impl.SetOnClick(fn)
}

// InvokeClick runs the item's click path synchronously on the caller's
// goroutine. For radio items, it checks the item and unchecks all other items
// in the same group before invoking the click callback. Safe for concurrent
// use from any goroutine; no-op when no click handler is set.
func (item *MenuItem) InvokeClick() {
	item.impl.InvokeClick()
}

// Menu represents a context menu for a system tray icon.
type Menu struct {
	impl *internal.Menu
}

// NewMenu creates an empty context menu.
func NewMenu() *Menu {
	return &Menu{impl: internal.NewMenu()}
}

// Add appends a normal menu item and returns it for dynamic updates.
func (m *Menu) Add(label string, onClick func()) *MenuItem {
	item := m.impl.Add(label, onClick)
	return &MenuItem{impl: item}
}

// AddCheckbox appends a checkbox menu item and returns it for dynamic updates.
// Clicking the item toggles its checked state before onClick runs, so onClick sees the new state
func (m *Menu) AddCheckbox(label string, checked bool, onClick func()) *MenuItem {
	item := m.impl.AddCheckbox(label, checked, onClick)
	return &MenuItem{impl: item}
}

// AddRadio appends an unchecked radio menu item belonging to the explicit group
// key and returns it for dynamic updates. Clicking the item, calling
// InvokeClick, or calling SetChecked(true) checks this item and unchecks all
// other radio items sharing the same group key in this menu, then invokes
// onClick on the click path.
func (m *Menu) AddRadio(group, label string, onClick func()) *MenuItem {
	item := m.impl.AddRadio(group, label, onClick)
	return &MenuItem{impl: item}
}

// AddSeparator appends a visual separator.
func (m *Menu) AddSeparator() *Menu {
	m.impl.AddSeparator()
	return m
}

// AddSubmenu appends a nested submenu and returns the item for dynamic updates.
func (m *Menu) AddSubmenu(label string, submenu *Menu) *MenuItem {
	item := m.impl.AddSubmenu(label, submenu.impl)
	return &MenuItem{impl: item}
}

// AddWithIcon appends a normal menu item with a PNG icon.
func (m *Menu) AddWithIcon(label string, icon []byte, onClick func()) *MenuItem {
	item := m.impl.AddWithIcon(label, icon, onClick)
	return &MenuItem{impl: item}
}
