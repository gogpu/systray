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
// Use SetLabel, SetChecked, SetDisabled, SetIcon, SetShortcut for dynamic updates.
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

// SetChecked changes the checked state.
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

// SetShortcut sets shortcut metadata (X11 key names for Linux DBusMenu).
// The caller is responsible for parsing accelerators and handling key events.
// Passing no keys clears the shortcut.
func (item *MenuItem) SetShortcut(keys ...string) {
	item.impl.SetShortcut(keys...)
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
func (m *Menu) AddCheckbox(label string, checked bool, onClick func()) *MenuItem {
	item := m.impl.AddCheckbox(label, checked, onClick)
	return &MenuItem{impl: item}
}

// AddRadio appends a radio menu item and returns it for dynamic updates.
// The caller manages checked state and mutual exclusion between items.
func (m *Menu) AddRadio(label string, checked bool, onClick func()) *MenuItem {
	item := m.impl.AddRadio(label, checked, onClick)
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
