//go:build linux

package internal

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/png"
	"log/slog"
	"os"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

// D-Bus well-known names and paths for the StatusNotifierItem protocol.
const (
	sniInterface     = "org.kde.StatusNotifierItem"
	sniPath          = "/StatusNotifierItem"
	menuInterface    = "com.canonical.dbusmenu"
	menuPath         = "/MenuBar"
	watcherInterface = "org.kde.StatusNotifierWatcher"
	watcherPath      = "/StatusNotifierWatcher"
	notifInterface   = "org.freedesktop.Notifications"
	notifPath        = "/org/freedesktop/Notifications"

	// SNI status values (D-Bus StatusNotifierItem spec).
	sniStatusPassive = "Passive"
	sniStatusActive  = "Active"

	// D-Bus introspection argument directions.
	dbusDirectionIn  = "in"
	dbusDirectionOut = "out"
)

// dbusPixmap represents an icon pixmap in the StatusNotifierItem protocol.
// D-Bus signature: (iiay) — width, height, ARGB32 big-endian pixel data.
type dbusPixmap struct {
	W    int32
	H    int32
	Data []byte
}

// dbusTooltip represents a tooltip in the StatusNotifierItem protocol.
// D-Bus signature: (sa(iiay)ss) — icon name, pixmaps, title, text.
type dbusTooltip struct {
	IconName string
	Pixmaps  []dbusPixmap
	Title    string
	Text     string
}

// linuxTray implements PlatformTray using D-Bus StatusNotifierItem (SNI).
// This is the standard tray protocol on modern Linux desktops (KDE, GNOME
// with AppIndicator, XFCE, Cinnamon, MATE, etc.) and replaces the legacy
// XEmbed system tray.
type linuxTray struct {
	conn       *dbus.Conn
	props      *prop.Properties
	menuProps  *prop.Properties
	busName    string
	externalID string
	itemIsMenu bool
	trayID     TrayID
	callbacks  *Callbacks

	menu         *Menu
	menuItems    map[int32]*MenuItem // stable dbus id -> item for Event dispatch
	itemIDs      map[uint32]int32    // MenuItem.ID() -> stable dbus menu item ID
	itemHasIcon  map[int32]bool      // dbus menu item IDs that currently have icon-data set
	layoutServed map[int32]uint32    // parent dbus id -> menuRev its children were last served at
	nextMenuID   int32               // monotonic, never reset or reused (0 is the root)
	menuRev      uint32              // layout revision for dbusmenu

	iconPixmap []dbusPixmap // cached ARGB pixmap
	tooltip    string
	appName    string // app_name for D-Bus Notify (default: empty)
	appIcon    string // app_icon for D-Bus Notify (default: empty — no icon)
	status     string // "Active" or "Passive"

	mu sync.RWMutex
	// dispatchMu serializes D-Bus menu lifecycle hooks and item clicks across
	// godbus handler goroutines. It is never held by setters/updaters and is
	// never acquired while holding mu, keeping lock order strictly
	// dispatchMu -> mu.
	dispatchMu sync.Mutex
	quit       chan struct{}
}

// NewPlatformTray creates a Linux system tray implementation via D-Bus SNI.
func NewPlatformTray(callbacks *Callbacks) PlatformTray {
	return &linuxTray{
		callbacks:    callbacks,
		menuItems:    make(map[int32]*MenuItem),
		itemIDs:      make(map[uint32]int32),
		itemHasIcon:  make(map[int32]bool),
		layoutServed: make(map[int32]uint32),
		nextMenuID:   1,
		status:       sniStatusPassive,
		quit:         make(chan struct{}),
	}
}

// SetExternalID sets the StatusNotifierItem "Id" property exported by Create.
// Must be called before Create; an empty ID falls back to the D-Bus bus name.
func (t *linuxTray) SetExternalID(id string) {
	t.externalID = id
}

// SetItemIsMenu sets the StatusNotifierItem "ItemIsMenu" property exported by Create.
// Must be called before Create.
func (t *linuxTray) SetItemIsMenu(isMenu bool) {
	t.itemIsMenu = isMenu
}

func (t *linuxTray) sniID() string {
	if t.externalID != "" {
		return t.externalID
	}
	return t.busName
}

// Create connects to the session D-Bus, registers the SNI bus name, exports
// the StatusNotifierItem and dbusmenu objects, and registers with the
// StatusNotifierWatcher.
func (t *linuxTray) Create() error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("connect to session bus: %w", err)
	}
	t.conn = conn

	// Request a unique bus name following the SNI convention.
	// Each tray gets its own private connection and unique bus name suffix,
	// so multiple trays in the same process don't collide.
	t.trayID = NewTrayID()
	t.busName = fmt.Sprintf("org.kde.StatusNotifierItem-%d-%d", os.Getpid(), t.trayID)
	reply, err := conn.RequestName(t.busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return fmt.Errorf("request bus name %s: %w", t.busName, err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("bus name %s already taken (reply=%d)", t.busName, reply)
	}

	// Export StatusNotifierItem service object.
	sniSvc := &sniService{tray: t}
	if err := conn.Export(sniSvc, sniPath, sniInterface); err != nil {
		return fmt.Errorf("export SNI service: %w", err)
	}

	// Export SNI properties.
	sniProps, err := prop.Export(conn, sniPath, prop.Map{
		sniInterface: {
			"Category":      {Value: "ApplicationStatus", Writable: false, Emit: prop.EmitConst, Callback: nil},
			"Id":            {Value: t.sniID(), Writable: false, Emit: prop.EmitConst, Callback: nil},
			"Title":         {Value: "", Writable: false, Emit: prop.EmitTrue, Callback: nil},
			"Status":        {Value: sniStatusPassive, Writable: false, Emit: prop.EmitTrue, Callback: nil},
			"IconName":      {Value: "", Writable: false, Emit: prop.EmitTrue, Callback: nil},
			"IconPixmap":    {Value: []dbusPixmap{}, Writable: false, Emit: prop.EmitTrue, Callback: nil},
			"ToolTip":       {Value: dbusTooltip{}, Writable: false, Emit: prop.EmitTrue, Callback: nil},
			"Menu":          {Value: dbus.ObjectPath(menuPath), Writable: false, Emit: prop.EmitConst, Callback: nil},
			"ItemIsMenu":    {Value: t.itemIsMenu, Writable: false, Emit: prop.EmitConst, Callback: nil},
			"WindowId":      {Value: int32(0), Writable: false, Emit: prop.EmitConst, Callback: nil},
			"IconThemePath": {Value: "", Writable: false, Emit: prop.EmitConst, Callback: nil},
		},
	})
	if err != nil {
		return fmt.Errorf("export SNI properties: %w", err)
	}
	t.props = sniProps

	// Export SNI introspection.
	sniIntro := introspect.NewIntrospectable(&introspect.Node{
		Name: sniPath,
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name: sniInterface,
				Methods: []introspect.Method{
					{Name: "Activate", Args: []introspect.Arg{
						{Name: "x", Type: "i", Direction: dbusDirectionIn},
						{Name: "y", Type: "i", Direction: dbusDirectionIn},
					}},
					{Name: "SecondaryActivate", Args: []introspect.Arg{
						{Name: "x", Type: "i", Direction: dbusDirectionIn},
						{Name: "y", Type: "i", Direction: dbusDirectionIn},
					}},
					{Name: "ContextMenu", Args: []introspect.Arg{
						{Name: "x", Type: "i", Direction: dbusDirectionIn},
						{Name: "y", Type: "i", Direction: dbusDirectionIn},
					}},
					{Name: "Scroll", Args: []introspect.Arg{
						{Name: "delta", Type: "i", Direction: dbusDirectionIn},
						{Name: "orientation", Type: "s", Direction: dbusDirectionIn},
					}},
				},
				Signals: []introspect.Signal{
					{Name: "NewTitle"},
					{Name: "NewIcon"},
					{Name: "NewToolTip"},
					{Name: "NewStatus", Args: []introspect.Arg{
						{Name: "status", Type: "s"},
					}},
				},
				Properties: sniProps.Introspection(sniInterface),
			},
		},
	})
	if err := conn.Export(sniIntro, sniPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return fmt.Errorf("export SNI introspection: %w", err)
	}

	// Export dbusmenu service object.
	menuSvc := &dbusMenuService{tray: t}
	if err := conn.Export(menuSvc, menuPath, menuInterface); err != nil {
		return fmt.Errorf("export dbusmenu service: %w", err)
	}

	// Export dbusmenu properties.
	menuPropMap, err := prop.Export(conn, menuPath, prop.Map{
		menuInterface: {
			"Version":       {Value: uint32(3), Writable: false, Emit: prop.EmitConst, Callback: nil},
			"TextDirection": {Value: "ltr", Writable: false, Emit: prop.EmitConst, Callback: nil},
			"Status":        {Value: "normal", Writable: false, Emit: prop.EmitConst, Callback: nil},
			"IconThemePath": {Value: []string{}, Writable: false, Emit: prop.EmitConst, Callback: nil},
		},
	})
	if err != nil {
		return fmt.Errorf("export dbusmenu properties: %w", err)
	}
	t.menuProps = menuPropMap

	// Export dbusmenu introspection.
	menuIntro := introspect.NewIntrospectable(&introspect.Node{
		Name: menuPath,
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name: menuInterface,
				Methods: []introspect.Method{
					{Name: "GetLayout", Args: []introspect.Arg{
						{Name: "parentId", Type: "i", Direction: dbusDirectionIn},
						{Name: "recursionDepth", Type: "i", Direction: dbusDirectionIn},
						{Name: "propertyNames", Type: "as", Direction: dbusDirectionIn},
						{Name: "revision", Type: "u", Direction: dbusDirectionOut},
						{Name: "layout", Type: "(ia{sv}av)", Direction: dbusDirectionOut},
					}},
					{Name: "GetGroupProperties", Args: []introspect.Arg{
						{Name: "ids", Type: "ai", Direction: dbusDirectionIn},
						{Name: "propertyNames", Type: "as", Direction: dbusDirectionIn},
						{Name: "properties", Type: "a(ia{sv})", Direction: dbusDirectionOut},
					}},
					{Name: "Event", Args: []introspect.Arg{
						{Name: "id", Type: "i", Direction: dbusDirectionIn},
						{Name: "eventId", Type: "s", Direction: dbusDirectionIn},
						{Name: "data", Type: "v", Direction: dbusDirectionIn},
						{Name: "timestamp", Type: "u", Direction: dbusDirectionIn},
					}},
					{Name: "AboutToShow", Args: []introspect.Arg{
						{Name: "id", Type: "i", Direction: dbusDirectionIn},
						{Name: "needUpdate", Type: "b", Direction: dbusDirectionOut},
					}},
					{Name: "EventGroup", Args: []introspect.Arg{
						{Name: "events", Type: "a(isvu)", Direction: dbusDirectionIn},
						{Name: "idErrors", Type: "ai", Direction: dbusDirectionOut},
					}},
					{Name: "AboutToShowGroup", Args: []introspect.Arg{
						{Name: "ids", Type: "ai", Direction: dbusDirectionIn},
						{Name: "updatesNeeded", Type: "ai", Direction: dbusDirectionOut},
						{Name: "idErrors", Type: "ai", Direction: dbusDirectionOut},
					}},
				},
				Signals: []introspect.Signal{
					{Name: "LayoutUpdated", Args: []introspect.Arg{
						{Name: "revision", Type: "u"},
						{Name: "parent", Type: "i"},
					}},
					{Name: "ItemsPropertiesUpdated", Args: []introspect.Arg{
						{Name: "updatedProps", Type: "a(ia{sv})"},
						{Name: "removedProps", Type: "a(ias)"},
					}},
				},
				Properties: menuPropMap.Introspection(menuInterface),
			},
		},
	})
	if err := conn.Export(menuIntro, menuPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return fmt.Errorf("export dbusmenu introspection: %w", err)
	}

	// Subscribe before registering so a late watcher cannot be missed.
	go t.watchWatcherRestart()

	return nil
}

// registerWithWatcher calls RegisterStatusNotifierItem on the StatusNotifierWatcher.
func (t *linuxTray) registerWithWatcher() error {
	obj := t.conn.Object(watcherInterface, watcherPath)
	call := obj.Call(watcherInterface+".RegisterStatusNotifierItem", 0, t.busName)
	if call.Err != nil {
		return fmt.Errorf("register status notifier item: %w", call.Err)
	}
	return nil
}

// watchWatcherRestart monitors D-Bus for the StatusNotifierWatcher restarting
// (e.g., when the DE panel restarts) and re-registers when it comes back.
func (t *linuxTray) watchWatcherRestart() {
	if err := t.conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherInterface),
	); err != nil {
		slog.Warn("systray: failed to add NameOwnerChanged match", "err", err)
		return
	}

	ch := make(chan *dbus.Signal, 4)
	t.conn.Signal(ch)
	defer t.conn.RemoveSignal(ch)

	// Register with the StatusNotifierWatcher after subscribing so a watcher
	// that starts concurrently cannot slip between registration and Signal().
	if err := t.registerWithWatcher(); err != nil {
		// Non-fatal: watcher may not be running yet.
		// The loop below will re-register when NameOwnerChanged arrives.
		slog.Warn("systray: initial watcher registration failed (watcher may not be running)",
			"err", err)
	}

	for {
		select {
		case sig, ok := <-ch:
			if !ok {
				return
			}
			if sig.Name != "org.freedesktop.DBus.NameOwnerChanged" {
				continue
			}
			// NameOwnerChanged args: name, old_owner, new_owner
			if len(sig.Body) < 3 {
				continue
			}
			newOwner, ok := sig.Body[2].(string)
			if !ok || newOwner == "" {
				// Watcher disappeared, not restarted.
				continue
			}
			// Watcher has a new owner — re-register.
			if err := t.registerWithWatcher(); err != nil {
				slog.Warn("systray: re-registration with watcher failed", "err", err)
			}

		case <-t.quit:
			return
		}
	}
}

// SetIcon converts PNG bytes to an ARGB32 pixmap and updates the SNI icon.
func (t *linuxTray) SetIcon(png []byte) error {
	if len(png) == 0 {
		return fmt.Errorf("empty icon data")
	}

	w, h, argb, err := pngToARGB(png)
	if err != nil {
		return fmt.Errorf("convert PNG to ARGB: %w", err)
	}

	t.mu.Lock()
	t.iconPixmap = []dbusPixmap{{W: int32(w), H: int32(h), Data: argb}}
	t.mu.Unlock()

	if t.props != nil {
		t.props.SetMust(sniInterface, "IconPixmap", t.iconPixmap)
		if err := t.emitSignal(sniInterface + ".NewIcon"); err != nil {
			slog.Warn("systray: emit NewIcon failed", "err", err)
		}
	}

	return nil
}

// SetTooltip updates the tooltip text displayed on hover.
func (t *linuxTray) SetTooltip(text string) error {
	t.mu.Lock()
	t.tooltip = text
	t.mu.Unlock()

	if t.props != nil {
		t.props.SetMust(sniInterface, "Title", text)
		t.props.SetMust(sniInterface, "ToolTip", dbusTooltip{
			IconName: "",
			Pixmaps:  nil,
			Title:    text,
			Text:     "",
		})
		if err := t.emitSignal(sniInterface + ".NewTitle"); err != nil {
			slog.Warn("systray: emit NewTitle failed", "err", err)
		}
	}

	return nil
}

// SetMenu attaches a context menu. The menu is exposed via the dbusmenu protocol.
//
// dbusmenu IDs are stable per MenuItem and are never reset or reused, so a
// stale activation ID can only ever resolve to the same item (if it is still
// in the menu) or to nothing — never to a different item.
func (t *linuxTray) SetMenu(menu *Menu) error {
	t.mu.Lock()
	t.menu = menu
	t.menuItems = make(map[int32]*MenuItem)
	if menu != nil {
		t.registerMenuItems(menu.Items)
	}
	// Drop bookkeeping for items no longer in the menu so itemIDs stays bounded
	// across frequent rebuilds. nextMenuID is monotonic, so a pruned ID is
	// never handed to a different item.
	for itemID, id := range t.itemIDs {
		if _, ok := t.menuItems[id]; !ok {
			delete(t.itemIDs, itemID)
		}
	}
	for id := range t.itemHasIcon {
		if _, ok := t.menuItems[id]; !ok {
			delete(t.itemHasIcon, id)
		}
	}
	for id := range t.layoutServed {
		if id != 0 {
			if _, ok := t.menuItems[id]; !ok {
				delete(t.layoutServed, id)
			}
		}
	}
	t.menuRev++
	rev := t.menuRev
	t.mu.Unlock()

	// Signal the DE that the menu layout has changed.
	if t.conn != nil {
		if err := t.conn.Emit(menuPath, menuInterface+".LayoutUpdated", rev, int32(0)); err != nil {
			slog.Warn("systray: emit LayoutUpdated failed", "err", err)
		}
	}

	return nil
}

// registerMenuItems records the dispatch map (stable dbus ID -> item) for the
// given tree and assigns each item its stable dbusmenu ID on first sight.
// Caller must hold t.mu.
func (t *linuxTray) registerMenuItems(items []*MenuItem) {
	t.registerMenuItemsSeen(items, make(map[uint32]struct{}))
}

// registerMenuItemsSeen assigns the IDs for one tree. dbusmenu requires the IDs
// in a layout to be unique, so an item that appears more than once in the same
// tree gets an extra ID for each further occurrence; the first one stays the
// ID that UpdateItem targets. Caller must hold t.mu.
func (t *linuxTray) registerMenuItemsSeen(items []*MenuItem, seen map[uint32]struct{}) {
	for _, item := range items {
		itemID := item.ID()
		id, ok := t.itemIDs[itemID]
		if !ok {
			id = t.nextMenuID
			t.nextMenuID++
			t.itemIDs[itemID] = id
		}
		if _, duplicate := seen[itemID]; duplicate {
			id = t.nextMenuID
			t.nextMenuID++
		}
		seen[itemID] = struct{}{}
		t.menuItems[id] = item
		if t.itemHasIcon == nil {
			t.itemHasIcon = make(map[int32]bool)
		}
		if len(item.snapshot().icon) > 0 {
			t.itemHasIcon[id] = true
		} else {
			delete(t.itemHasIcon, id)
		}
		if item.Type == MenuItemSubmenu && item.Submenu != nil {
			t.registerMenuItemsSeen(item.Submenu.Items, seen)
		}
	}
}

// dbusID returns the item's stable dbusmenu ID, or 0 if it is not part of the
// current menu. Callers must hold t.mu.
func (t *linuxTray) dbusID(item *MenuItem) int32 {
	return t.itemIDs[item.ID()]
}

// UpdateItem updates a single menu item's properties and emits ItemsPropertiesUpdated
// so the desktop environment refreshes the item in-place without a full layout rebuild.
func (t *linuxTray) UpdateItem(item *MenuItem) error {
	return t.updateItem(item.snapshot())
}

func (t *linuxTray) updateItem(item menuItemSnapshot) error {
	updated, removed, ok := t.buildItemUpdate(item)
	if !ok || t.conn == nil {
		return nil
	}

	return t.conn.Emit(menuPath, menuInterface+".ItemsPropertiesUpdated", updated, removed)
}

func (t *linuxTray) buildItemUpdate(item menuItemSnapshot) ([]menuItemProps, []menuItemRemovedProps, bool) {
	t.mu.Lock()
	menuID, ok := t.itemIDs[item.id]
	if ok {
		// The item's ID is permanent while it is in the menu, but it must
		// still be part of the current menu for an in-place update to apply.
		_, ok = t.menuItems[menuID]
	}
	if !ok {
		t.mu.Unlock()
		return nil, nil, false
	}
	hadIcon := t.itemHasIcon[menuID]
	if len(item.icon) > 0 {
		if t.itemHasIcon == nil {
			t.itemHasIcon = make(map[int32]bool)
		}
		t.itemHasIcon[menuID] = true
	} else if hadIcon {
		delete(t.itemHasIcon, menuID)
	}
	t.mu.Unlock()

	updated, removed := menuItemUpdatePayload(menuID, item, hadIcon)
	return updated, removed, true
}

func menuItemUpdatePayload(menuID int32, item menuItemSnapshot, hadIcon bool) ([]menuItemProps, []menuItemRemovedProps) {
	props := make(map[string]dbus.Variant)
	props["label"] = dbus.MakeVariant(item.label)
	if item.disabled {
		props["enabled"] = dbus.MakeVariant(false)
	} else {
		props["enabled"] = dbus.MakeVariant(true)
	}
	if item.itemType == MenuItemCheckbox || item.itemType == MenuItemRadio {
		if item.checked {
			props["toggle-state"] = dbus.MakeVariant(int32(1))
		} else {
			props["toggle-state"] = dbus.MakeVariant(int32(0))
		}
	}
	removed := []menuItemRemovedProps{}
	if len(item.icon) > 0 {
		props["icon-data"] = dbus.MakeVariant(item.icon)
	} else if hadIcon {
		removed = append(removed, menuItemRemovedProps{ID: menuID, Props: []string{"icon-data"}})
	}

	updated := []menuItemProps{{ID: menuID, Props: props}}

	return updated, removed
}

// SetAppName sets the application name used in D-Bus Notify calls.
func (t *linuxTray) SetAppName(name string) {
	t.appName = name
}

// SetAppIcon sets the icon shown in D-Bus Notify calls: an icon theme name or
// a file path, passed to the notification server as app_icon. Empty means no
// icon.
func (t *linuxTray) SetAppIcon(icon string) {
	t.appIcon = icon
}

// notifyArgs builds the org.freedesktop.Notifications.Notify arguments.
func (t *linuxTray) notifyArgs(title, message string) []interface{} {
	return []interface{}{
		t.appName,                 // app_name
		uint32(0),                 // replaces_id
		t.appIcon,                 // app_icon
		title,                     // summary
		message,                   // body
		[]string{},                // actions
		map[string]dbus.Variant{}, // hints
		int32(-1),                 // expire_timeout (-1 = server default)
	}
}

// ShowNotification displays a desktop notification via org.freedesktop.Notifications.
func (t *linuxTray) ShowNotification(title, message string) error {
	if t.conn == nil {
		return fmt.Errorf("dbus connection not established")
	}

	obj := t.conn.Object(notifInterface, notifPath)
	call := obj.Call(notifInterface+".Notify", 0, t.notifyArgs(title, message)...)
	if call.Err != nil {
		return fmt.Errorf("notify: %w", call.Err)
	}

	return nil
}

// Show makes the tray icon visible by setting the SNI status to "Active".
func (t *linuxTray) Show() error {
	t.mu.Lock()
	t.status = sniStatusActive
	t.mu.Unlock()

	if t.props != nil {
		t.props.SetMust(sniInterface, "Status", sniStatusActive)
		if err := t.emitSignal(sniInterface+".NewStatus", sniStatusActive); err != nil {
			slog.Warn("systray: emit NewStatus failed", "err", err)
		}
	}

	return nil
}

// Hide makes the tray icon invisible by setting the SNI status to "Passive".
func (t *linuxTray) Hide() error {
	t.mu.Lock()
	t.status = sniStatusPassive
	t.mu.Unlock()

	if t.props != nil {
		t.props.SetMust(sniInterface, "Status", sniStatusPassive)
		if err := t.emitSignal(sniInterface+".NewStatus", sniStatusPassive); err != nil {
			slog.Warn("systray: emit NewStatus failed", "err", err)
		}
	}

	return nil
}

// Bounds returns (0, 0, 0, 0) because the SNI protocol does not expose
// the physical position of the tray icon on screen.
func (t *linuxTray) Bounds() (int, int, int, int) {
	return 0, 0, 0, 0
}

// Run blocks the calling goroutine until Destroy is called.
// D-Bus message dispatch is handled internally by godbus on its own
// goroutine, so we simply wait for the quit signal.
func (t *linuxTray) Run() error {
	<-t.quit
	return nil
}

// Destroy releases all D-Bus resources: emits "Passive" status, releases
// the bus name, and closes the connection.
func (t *linuxTray) Destroy() {
	// Signal Passive status to the DE.
	if t.conn != nil && t.props != nil {
		t.props.SetMust(sniInterface, "Status", sniStatusPassive)
		if err := t.emitSignal(sniInterface+".NewStatus", sniStatusPassive); err != nil {
			slog.Warn("systray: emit NewStatus (Passive) on destroy failed", "err", err)
		}
	}

	if t.conn != nil {
		if _, err := t.conn.ReleaseName(t.busName); err != nil {
			slog.Warn("systray: ReleaseName failed", "err", err)
		}
		if err := t.conn.Close(); err != nil {
			slog.Warn("systray: Close connection failed", "err", err)
		}
		t.conn = nil
		t.props = nil
	}

	// Unblock Run().
	select {
	case <-t.quit:
		// Already closed.
	default:
		close(t.quit)
	}
}

// emitSignal emits a D-Bus signal on the SNI object path.
func (t *linuxTray) emitSignal(name string, values ...interface{}) error {
	return t.conn.Emit(sniPath, name, values...)
}

// --- StatusNotifierItem D-Bus service ---

// sniService implements the org.kde.StatusNotifierItem D-Bus methods.
type sniService struct {
	tray *linuxTray
}

// Activate is called when the user clicks the tray icon (primary action).
func (s *sniService) Activate(x, y int32) *dbus.Error {
	if s.tray.callbacks != nil && s.tray.callbacks.OnClick != nil {
		s.tray.callbacks.OnClick()
	}
	return nil
}

// SecondaryActivate is called on middle-click or similar secondary activation.
func (s *sniService) SecondaryActivate(x, y int32) *dbus.Error {
	if s.tray.callbacks != nil && s.tray.callbacks.OnDoubleClick != nil {
		s.tray.callbacks.OnDoubleClick()
	}
	return nil
}

// ContextMenu is called when the user right-clicks the tray icon.
// The menu is typically handled via the dbusmenu protocol, but some
// implementations also call this method.
func (s *sniService) ContextMenu(x, y int32) *dbus.Error {
	if s.tray.callbacks != nil && s.tray.callbacks.OnRightClick != nil {
		s.tray.callbacks.OnRightClick()
	}
	return nil
}

// Scroll is called when the user scrolls over the tray icon.
func (s *sniService) Scroll(delta int32, orientation string) *dbus.Error {
	// Scroll is not exposed in the public API.
	return nil
}

// --- dbusmenu D-Bus service ---

// menuLayout represents a single menu item in the dbusmenu layout tree.
// D-Bus signature: (ia{sv}av) — id, properties, children.
type menuLayout struct {
	V0 int32                   // item ID (0 = root)
	V1 map[string]dbus.Variant // properties
	V2 []dbus.Variant          // children (each is another menuLayout)
}

// menuItemProps is used for GetGroupProperties response.
// D-Bus signature: (ia{sv}).
type menuItemProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

// menuItemRemovedProps is used for ItemsPropertiesUpdated removed-properties parameter.
// D-Bus signature: (ias).
type menuItemRemovedProps struct {
	ID    int32
	Props []string
}

// menuEvent represents a single event in EventGroup.
// D-Bus signature: (isvu).
type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

// dbusMenuService implements the com.canonical.dbusmenu D-Bus methods.
type dbusMenuService struct {
	tray *linuxTray
}

// GetLayout returns the menu tree starting from parentID.
func (m *dbusMenuService) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, menuLayout, *dbus.Error) {
	m.tray.mu.Lock()
	defer m.tray.mu.Unlock()

	rev := m.tray.menuRev
	layout := m.buildLayout(parentID, recursionDepth, 0)

	// Record that this parent's children were served at rev, so AboutToShow
	// does not ask the host to fetch them again until the revision changes.
	// recursionDepth 0 returns no children, so there is nothing served.
	if recursionDepth != 0 {
		if m.tray.layoutServed == nil {
			m.tray.layoutServed = make(map[int32]uint32)
		}
		m.tray.layoutServed[parentID] = rev
	}

	return rev, layout, nil
}

// buildLayout constructs the dbusmenu layout tree recursively.
func (m *dbusMenuService) buildLayout(id int32, maxDepth int32, currentDepth int32) menuLayout {
	if id == 0 {
		// Root node.
		rootProps := map[string]dbus.Variant{
			"children-display": dbus.MakeVariant("submenu"),
		}
		var children []dbus.Variant
		if maxDepth != 0 && m.tray.menu != nil {
			children = m.buildChildren(m.tray.menu.Items, maxDepth, currentDepth+1)
		}
		return menuLayout{V0: 0, V1: rootProps, V2: children}
	}

	// Non-root: find the item by ID.
	item, ok := m.tray.menuItems[id]
	if !ok {
		return menuLayout{V0: id, V1: map[string]dbus.Variant{}, V2: nil}
	}

	props := m.itemProperties(item.snapshot())
	var children []dbus.Variant
	if item.Type == MenuItemSubmenu && item.Submenu != nil && maxDepth != 0 {
		children = m.buildChildren(item.Submenu.Items, maxDepth, currentDepth+1)
	}

	return menuLayout{V0: id, V1: props, V2: children}
}

// buildChildren creates dbus.Variant entries for a list of menu items.
// Each entry reports the item's stable dbusmenu ID (assigned by SetMenu), so
// the layout and the Event dispatch map always agree.
func (m *dbusMenuService) buildChildren(items []*MenuItem, maxDepth int32, currentDepth int32) []dbus.Variant {
	children := make([]dbus.Variant, 0, len(items))

	for _, item := range items {
		id := m.tray.dbusID(item)
		if id == 0 {
			// Not part of the registered menu; 0 is the root ID.
			continue
		}

		props := m.itemProperties(item.snapshot())
		var subChildren []dbus.Variant

		if item.Type == MenuItemSubmenu && item.Submenu != nil {
			if maxDepth < 0 || currentDepth < maxDepth {
				subChildren = m.buildChildren(item.Submenu.Items, maxDepth, currentDepth+1)
			}
		}

		child := menuLayout{V0: id, V1: props, V2: subChildren}
		children = append(children, dbus.MakeVariant(child))
	}

	return children
}

// itemProperties converts a MenuItem to dbusmenu properties.
func (m *dbusMenuService) itemProperties(item menuItemSnapshot) map[string]dbus.Variant {
	props := make(map[string]dbus.Variant)

	switch item.itemType {
	case MenuItemSeparator:
		props["type"] = dbus.MakeVariant("separator")

	case MenuItemCheckbox, MenuItemRadio:
		props["label"] = dbus.MakeVariant(item.label)
		toggleType := "checkmark"
		if item.itemType == MenuItemRadio {
			toggleType = "radio"
		}
		props["toggle-type"] = dbus.MakeVariant(toggleType)
		if item.checked {
			props["toggle-state"] = dbus.MakeVariant(int32(1))
		} else {
			props["toggle-state"] = dbus.MakeVariant(int32(0))
		}
		if item.disabled {
			props["enabled"] = dbus.MakeVariant(false)
		}

	case MenuItemSubmenu:
		props["label"] = dbus.MakeVariant(item.label)
		props["children-display"] = dbus.MakeVariant("submenu")
		if item.disabled {
			props["enabled"] = dbus.MakeVariant(false)
		}

	default: // MenuItemNormal
		props["label"] = dbus.MakeVariant(item.label)
		if item.disabled {
			props["enabled"] = dbus.MakeVariant(false)
		}
	}

	if item.itemType != MenuItemSeparator && len(item.icon) > 0 {
		props["icon-data"] = dbus.MakeVariant(item.icon)
	}

	return props
}

// GetGroupProperties returns properties for a set of menu items.
func (m *dbusMenuService) GetGroupProperties(ids []int32, propertyNames []string) ([]menuItemProps, *dbus.Error) {
	m.tray.mu.RLock()
	defer m.tray.mu.RUnlock()

	result := make([]menuItemProps, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			result = append(result, menuItemProps{
				ID: 0,
				Props: map[string]dbus.Variant{
					"children-display": dbus.MakeVariant("submenu"),
				},
			})
			continue
		}
		item, ok := m.tray.menuItems[id]
		if !ok {
			continue
		}
		result = append(result, menuItemProps{
			ID:    id,
			Props: m.itemProperties(item.snapshot()),
		})
	}

	return result, nil
}

// hasMenu reports whether a non-empty menu is currently attached.
func (t *linuxTray) hasMenu() bool {
	t.mu.RLock()
	has := t.menu != nil && len(t.menu.Items) > 0
	t.mu.RUnlock()
	return has
}

// notifyMenuOpen invokes OnMenuOpen serialized with menu close/click dispatch
// when a menu is attached. Caller must not hold t.mu.
func (t *linuxTray) notifyMenuOpen() {
	if !t.hasMenu() {
		return
	}
	t.dispatchMu.Lock()
	defer t.dispatchMu.Unlock()
	t.callbacks.InvokeMenuOpen()
}

// notifyMenuClose invokes OnMenuClose serialized with menu open/click dispatch
// when a menu is attached. Caller must not hold t.mu.
func (t *linuxTray) notifyMenuClose() {
	if !t.hasMenu() {
		return
	}
	t.dispatchMu.Lock()
	defer t.dispatchMu.Unlock()
	t.callbacks.InvokeMenuClose()
}

// Event handles menu item activation and root menu close events from the DE.
func (m *dbusMenuService) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	switch eventID {
	case "closed":
		if id == 0 {
			m.tray.notifyMenuClose()
		}
		return nil
	case "clicked":
	default:
		return nil
	}

	m.tray.mu.RLock()
	item, ok := m.tray.menuItems[id]
	m.tray.mu.RUnlock()

	if !ok {
		return nil
	}

	m.tray.dispatchMu.Lock()
	defer m.tray.dispatchMu.Unlock()
	item.InvokeClick()

	return nil
}

// AboutToShow is called before a menu or submenu is shown. For the root menu
// (id == 0), it invokes OnMenuOpen outside tray.mu before returning so hooks
// can update existing menu items in place prior to display. Returns whether
// the layout needs updating: true when the children were never served at the
// current menu revision, so the host fetches GetLayout again.
func (m *dbusMenuService) AboutToShow(id int32) (bool, *dbus.Error) {
	if id == 0 {
		m.tray.notifyMenuOpen()
	}
	return m.tray.markLayoutStale(id), nil
}

// markLayoutStale reports whether the submenu's layout is stale since it was
// last served, and records the current revision as served. Non-submenu ids
// have no layout to refresh and answer false.
func (t *linuxTray) markLayoutStale(id int32) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	if id != 0 {
		item, ok := t.menuItems[id]
		if !ok || item.Type != MenuItemSubmenu {
			return false
		}
	}
	if t.layoutServed == nil {
		t.layoutServed = make(map[int32]uint32)
	}
	served, seen := t.layoutServed[id]
	t.layoutServed[id] = t.menuRev
	return !seen || served != t.menuRev
}

// EventGroup handles a batch of menu events.
func (m *dbusMenuService) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	var idErrors []int32
	for _, ev := range events {
		if err := m.Event(ev.ID, ev.EventID, ev.Data, ev.Timestamp); err != nil {
			idErrors = append(idErrors, ev.ID)
		}
	}
	if idErrors == nil {
		idErrors = []int32{}
	}
	return idErrors, nil
}

// AboutToShowGroup handles a batch of AboutToShow calls: it invokes OnMenuOpen
// once if the root menu (id == 0) is present, and returns the ids whose layout
// needs updating along with the ids that were not found.
func (m *dbusMenuService) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	updates := make([]int32, 0, len(ids))
	idErrors := make([]int32, 0)
	notifiedOpen := false
	for _, id := range ids {
		m.tray.mu.RLock()
		item, ok := m.tray.menuItems[id]
		m.tray.mu.RUnlock()
		if id != 0 && (!ok || item.Type != MenuItemSubmenu) {
			idErrors = append(idErrors, id)
			continue
		}
		if id == 0 && !notifiedOpen {
			m.tray.notifyMenuOpen()
			notifiedOpen = true
		}
		if m.tray.markLayoutStale(id) {
			updates = append(updates, id)
		}
	}
	return updates, idErrors, nil
}

// --- PNG to ARGB conversion ---

// pngToARGB decodes a PNG image and converts it to ARGB32 big-endian pixel
// data, as required by the StatusNotifierItem IconPixmap property.
// Each pixel is 4 bytes: A, R, G, B (network byte order / big-endian).
func pngToARGB(data []byte) (w, h int, argb []byte, err error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, 0, nil, fmt.Errorf("decode PNG: %w", err)
	}

	bounds := img.Bounds()
	w = bounds.Dx()
	h = bounds.Dy()
	argb = make([]byte, w*h*4)

	idx := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			// RGBA() returns pre-multiplied 16-bit values.
			// Convert to 8-bit and write ARGB big-endian.
			binary.BigEndian.PutUint32(argb[idx:], (a>>8)<<24|(r>>8)<<16|(g>>8)<<8|(b>>8))
			idx += 4
		}
	}

	return w, h, argb, nil
}
