//go:build windows

package internal

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// procGetMenuItemInfoW is used only by tests to verify that SetMenuItemInfoW
// updates landed on the native Win32 menu.
var procGetMenuItemInfoW = windows.NewLazySystemDLL("user32.dll").NewProc("GetMenuItemInfoW")

// procIsMenu is used only by tests to check whether an HMENU is still valid,
// i.e. whether it was freed.
var procIsMenu = windows.NewLazySystemDLL("user32.dll").NewProc("IsMenu")

func isMenu(t *testing.T, hmenu uintptr) bool {
	t.Helper()
	ret, _, _ := procIsMenu.Call(hmenu)
	return ret != 0
}

// getMenuItemInfo reads back a native menu item's string and state via
// GetMenuItemInfoW, mirroring the menuItemInfoW layout used by SetMenuItemInfoW.
func getMenuItemInfo(t *testing.T, hmenu uintptr, uItem uintptr, byPosition bool) (string, uint32) {
	t.Helper()

	buf := make([]uint16, 256)
	mii := menuItemInfoW{
		cbSize:     uint32(unsafe.Sizeof(menuItemInfoW{})),
		fMask:      miimString | miimState,
		dwTypeData: &buf[0],
		cch:        uint32(len(buf)),
	}

	fByPosition := uintptr(0)
	if byPosition {
		fByPosition = 1
	}
	ret, _, _ := procGetMenuItemInfoW.Call(hmenu, uItem, fByPosition, uintptr(unsafe.Pointer(&mii)))
	if ret == 0 {
		t.Fatalf("GetMenuItemInfoW failed for hmenu=%#x uItem=%#x byPosition=%v", hmenu, uItem, byPosition)
	}

	return windows.UTF16ToString(buf), mii.fState
}

// newTestWin32Tray builds a real Win32 tray without creating the hidden
// window: buildHMENU/populateMenu/UpdateItem do not require an HWND.
func newTestWin32Tray() *win32Tray {
	return NewPlatformTray(nil).(*win32Tray)
}

func TestMakeNIDEnablesHoverTooltip(t *testing.T) {
	tray := newTestWin32Tray()
	tray.tooltip = "Test Tooltip"
	data := tray.makeNID()
	if data.uFlags&nifShowTip == 0 {
		t.Fatal("notification icon must enable NIF_SHOWTIP for version 4 hover tooltips")
	}
	if data.uFlags&nifTip == 0 {
		t.Fatal("notification icon must include tooltip text")
	}
	if got := windows.UTF16ToString(data.szTip[:]); got != tray.tooltip {
		t.Errorf("tooltip = %q, want %q", got, tray.tooltip)
	}
}

func TestShouldStopWin32MessageLoop(t *testing.T) {
	tests := []struct {
		name                string
		remainingTrays      int
		wantMessageLoopStop bool
	}{
		{name: "last tray removed", remainingTrays: 0, wantMessageLoopStop: true},
		{name: "one tray remains", remainingTrays: 1, wantMessageLoopStop: false},
		{name: "multiple trays remain", remainingTrays: 2, wantMessageLoopStop: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := shouldStopWin32MessageLoop(test.remainingTrays); got != test.wantMessageLoopStop {
				t.Errorf("shouldStopWin32MessageLoop(%d) = %v, want %v", test.remainingTrays, got, test.wantMessageLoopStop)
			}
		})
	}
}

func TestUpdateItem_SubmenuContainer_Label(t *testing.T) {
	tray := newTestWin32Tray()

	sub := NewMenu()
	sub.Add("SubItem", nil)

	root := NewMenu()
	root.Add("Top", nil)
	root.AddSeparator()
	container := root.AddSubmenu("Options", sub)
	root.Add("Bottom", nil)

	if err := tray.SetMenu(root); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	defer procDestroyMenu.Call(tray.hmenu)

	// Native layout: Top(0), separator(1), Options(2), Bottom(3).
	pos, ok := tray.menuState.pos[container.ID()]
	if !ok {
		t.Fatal("submenu container not registered in pos map")
	}
	if pos != 2 {
		t.Errorf("container position = %d, want 2", pos)
	}

	container.Label = "Settings"
	if err := tray.UpdateItem(container); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}

	got, _ := getMenuItemInfo(t, tray.hmenu, uintptr(pos), true)
	if got != "Settings" {
		t.Errorf("container label = %q, want %q", got, "Settings")
	}
}

func TestUpdateItem_SubmenuContainer_Disabled(t *testing.T) {
	tray := newTestWin32Tray()

	sub := NewMenu()
	sub.Add("SubItem", nil)

	root := NewMenu()
	container := root.AddSubmenu("Options", sub)

	if err := tray.SetMenu(root); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	defer procDestroyMenu.Call(tray.hmenu)

	pos, ok := tray.menuState.pos[container.ID()]
	if !ok {
		t.Fatal("submenu container not registered in pos map")
	}

	container.Disabled = true
	if err := tray.UpdateItem(container); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}
	_, state := getMenuItemInfo(t, tray.hmenu, uintptr(pos), true)
	if state&mfsDisabled == 0 {
		t.Errorf("container state = %#x, want MFS_DISABLED set", state)
	}

	container.Disabled = false
	if err := tray.UpdateItem(container); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}
	_, state = getMenuItemInfo(t, tray.hmenu, uintptr(pos), true)
	if state&mfsDisabled != 0 {
		t.Errorf("container state = %#x, want MFS_DISABLED clear", state)
	}
}

func TestUpdateItem_SubmenuContainer_Nested(t *testing.T) {
	tray := newTestWin32Tray()

	level3 := NewMenu()
	level3.Add("Deep", nil)

	level2 := NewMenu()
	container2 := level2.AddSubmenu("Level2", level3)

	level1 := NewMenu()
	container1 := level1.AddSubmenu("Level1", level2)

	root := NewMenu()
	root.AddSubmenu("RootSub", level1)

	if err := tray.SetMenu(root); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	defer procDestroyMenu.Call(tray.hmenu)

	// container1 lives inside the root submenu's HMENU at position 0.
	pos1, ok := tray.menuState.pos[container1.ID()]
	if !ok {
		t.Fatal("nested container Level1 not registered in pos map")
	}
	if pos1 != 0 {
		t.Errorf("Level1 position = %d, want 0", pos1)
	}
	hmenu1, ok := tray.menuState.owners[container1.ID()]
	if !ok {
		t.Fatal("nested container Level1 not registered in owners map")
	}
	if hmenu1 == tray.hmenu {
		t.Error("Level1 owning HMENU should be the root submenu, not the root menu")
	}

	container1.Label = "Renamed"
	if err := tray.UpdateItem(container1); err != nil {
		t.Fatalf("UpdateItem Level1: %v", err)
	}
	got, _ := getMenuItemInfo(t, hmenu1, uintptr(pos1), true)
	if got != "Renamed" {
		t.Errorf("Level1 label = %q, want %q", got, "Renamed")
	}

	// container2 lives inside level2's HMENU at position 0.
	pos2, ok := tray.menuState.pos[container2.ID()]
	if !ok {
		t.Fatal("nested container Level2 not registered in pos map")
	}
	if pos2 != 0 {
		t.Errorf("Level2 position = %d, want 0", pos2)
	}
	hmenu2, ok := tray.menuState.owners[container2.ID()]
	if !ok {
		t.Fatal("nested container Level2 not registered in owners map")
	}

	container2.Label = "Renamed2"
	if err := tray.UpdateItem(container2); err != nil {
		t.Fatalf("UpdateItem Level2: %v", err)
	}
	got, _ = getMenuItemInfo(t, hmenu2, uintptr(pos2), true)
	if got != "Renamed2" {
		t.Errorf("Level2 label = %q, want %q", got, "Renamed2")
	}
}

func TestUpdateItem_NormalItem_Regression(t *testing.T) {
	tray := newTestWin32Tray()

	sub := NewMenu()
	subItem := sub.Add("SubItem", nil)

	root := NewMenu()
	top := root.Add("Top", nil)
	root.AddSubmenu("Options", sub)

	if err := tray.SetMenu(root); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	defer procDestroyMenu.Call(tray.hmenu)

	// Root-level item resolves by command ID.
	top.Label = "Tops"
	if err := tray.UpdateItem(top); err != nil {
		t.Fatalf("UpdateItem top: %v", err)
	}
	got, _ := getMenuItemInfo(t, tray.hmenu, uintptr(top.ID()), false)
	if got != "Tops" {
		t.Errorf("top label = %q, want %q", got, "Tops")
	}

	// Item inside a submenu resolves by command ID on the submenu's HMENU.
	subItem.Label = "Subbed"
	if err := tray.UpdateItem(subItem); err != nil {
		t.Fatalf("UpdateItem subItem: %v", err)
	}
	got, _ = getMenuItemInfo(t, tray.menuState.owners[subItem.ID()], uintptr(subItem.ID()), false)
	if got != "Subbed" {
		t.Errorf("sub item label = %q, want %q", got, "Subbed")
	}
}

func TestSetMenu_CommandIDsAreStablePerItem(t *testing.T) {
	tray := newTestWin32Tray()

	shared := NewMenu().Add("Shared", nil)
	removed := NewMenu().Add("Removed", nil)

	menuA := NewMenu()
	menuA.Items = append(menuA.Items, shared, removed)

	if err := tray.SetMenu(menuA); err != nil {
		t.Fatalf("SetMenu A: %v", err)
	}
	if _, ok := tray.menuState.cmd[shared.ID()]; !ok {
		t.Fatal("shared item missing from cmd map after first SetMenu")
	}

	// Rebuild with the same *MenuItem (shared) plus a brand new one; the
	// removed item is gone from the new menu.
	fresh := NewMenu().Add("Fresh", nil)
	menuB := NewMenu()
	menuB.Items = append(menuB.Items, shared, fresh)

	if err := tray.SetMenu(menuB); err != nil {
		t.Fatalf("SetMenu B: %v", err)
	}
	defer func() { destroyMenu(tray.hmenu) }()

	// Native menu entries are addressed by the stable item ID.
	if got, _ := getMenuItemInfo(t, tray.hmenu, uintptr(shared.ID()), false); got != "Shared" {
		t.Errorf("shared item native label = %q, want %q", got, "Shared")
	}
	if got, _ := getMenuItemInfo(t, tray.hmenu, uintptr(fresh.ID()), false); got != "Fresh" {
		t.Errorf("fresh item native label = %q, want %q", got, "Fresh")
	}

	// A stale ID for an item that was removed must not dispatch after rebuild.
	if _, ok := tray.menuState.cmd[removed.ID()]; ok {
		t.Error("removed item's command ID still dispatches after rebuild")
	}

	// Core invariant: every command ID maps to the item carrying that same
	// stable ID, so a stale command ID can never fire a different item.
	for cmdID, item := range tray.menuState.cmd {
		if item.ID() != cmdID {
			t.Errorf("cmd[%d] maps to item %d (aliasing)", cmdID, item.ID())
		}
	}
}

// openPopupState mimics what showContextMenu does before it calls
// TrackPopupMenu: it snapshots the menu that is about to be displayed.
func openPopupState(tray *win32Tray) *menuItemMap {
	tray.menuMu.Lock()
	defer tray.menuMu.Unlock()
	state := tray.menuState
	tray.popupOpen = true
	tray.popupHMenu = tray.hmenu
	return state
}

// TestPopup_ClickUsesDisplayedMenu_AfterRebuild is the regression for the
// reported bug: a background SetMenu rebuilds the menu while the popup is open.
// Clicking "View Logs" on the displayed menu must still dispatch that item and
// never a different one.
func TestPopup_ClickUsesDisplayedMenu_AfterRebuild(t *testing.T) {
	tray := newTestWin32Tray()

	var fired []string
	build := func(big bool) *Menu {
		sub := NewMenu()
		sub.Add("Sub item 1", func() { fired = append(fired, "Sub item 1") })
		sub.Add("Sub item 2", func() { fired = append(fired, "Sub item 2") })
		if big {
			sub.Add("Sub item 3", func() { fired = append(fired, "Sub item 3") })
		}
		root := NewMenu()
		root.AddSubmenu("Submenu", sub)
		root.Add("View Logs", func() { fired = append(fired, "View Logs") })
		if !big {
			root.Add("Noop", func() { fired = append(fired, "Noop") })
		}
		root.Add("Quit", func() { fired = append(fired, "Quit") })
		return root
	}

	small := build(false)
	if err := tray.SetMenu(small); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	viewLogs := small.Items[1]
	displayed := openPopupState(tray)
	displayedHMenu := displayed.hmenu

	// A fresh tree of the opposite shape is published while the popup is open.
	if err := tray.SetMenu(build(true)); err != nil {
		t.Fatalf("background SetMenu: %v", err)
	}

	// The menu on screen must not have been renumbered out from under the user.
	tray.menuMu.Lock()
	if tray.menuState != displayed {
		tray.menuMu.Unlock()
		t.Fatal("menu was republished while a popup was open")
	}
	if tray.hmenu != displayedHMenu {
		tray.menuMu.Unlock()
		t.Fatalf("displayed HMENU changed: %#x -> %#x", displayedHMenu, tray.hmenu)
	}
	tray.menuMu.Unlock()

	// "View Logs" is clicked on the displayed menu.
	got := tray.endPopup(viewLogs.ID(), displayed)
	if got != viewLogs {
		t.Fatalf("click resolved to %v, want %v", got, viewLogs)
	}
	if got != nil && got.OnClick != nil {
		got.OnClick()
	}

	if len(fired) != 1 || fired[0] != "View Logs" {
		t.Fatalf("fired %v, want [View Logs]", fired)
	}

	// The queued menu became current, and the menu the popup displayed is gone.
	tray.menuMu.Lock()
	nowHMenu, nowState := tray.hmenu, tray.menuState
	popupHMenu, pending := tray.popupHMenu, tray.pendingHMenu
	tray.menuMu.Unlock()

	if popupHMenu != 0 {
		t.Errorf("popup handle not cleared: %#x", popupHMenu)
	}
	if pending != 0 {
		t.Errorf("pending handle not cleared: %#x", pending)
	}
	if nowHMenu == displayedHMenu || nowHMenu == 0 {
		t.Errorf("queued menu not published: hmenu=%#x displayed=%#x", nowHMenu, displayedHMenu)
	}
	if nowState == displayed {
		t.Error("dispatch map still points at the menu the popup displayed")
	}
	// The rebuilt tree reuses no item IDs from the old one, so its own IDs must
	// resolve to its own items only.
	for cmdID, item := range nowState.cmd {
		if item.ID() != cmdID {
			t.Errorf("cmd[%d] maps to item %d (aliasing)", cmdID, item.ID())
		}
	}
	destroyMenu(nowHMenu)
}

// TestPopup_StaleIDFromDisplayedMenuNeverAliases covers the reverse direction:
// the ID the popup reports is looked up only in the menu that was displayed.
// A rebuild that replaced an item at the same position must not receive the
// click.
func TestPopup_StaleIDFromDisplayedMenuNeverAliases(t *testing.T) {
	tray := newTestWin32Tray()

	var fired []string
	alpha := NewMenu().Add("Alpha", func() { fired = append(fired, "alpha") })
	beta := NewMenu().Add("Beta", func() { fired = append(fired, "beta") })
	gamma := NewMenu().Add("Gamma", func() { fired = append(fired, "gamma") })
	menuA := NewMenu()
	menuA.Items = append(menuA.Items, alpha, beta, gamma)
	if err := tray.SetMenu(menuA); err != nil {
		t.Fatalf("SetMenu A: %v", err)
	}

	displayed := openPopupState(tray)

	// Gamma is replaced by a brand new Delta item.
	delta := NewMenu().Add("Delta", func() { fired = append(fired, "delta") })
	menuB := NewMenu()
	menuB.Items = append(menuB.Items, alpha, beta, delta)
	if err := tray.SetMenu(menuB); err != nil {
		t.Fatalf("SetMenu B: %v", err)
	}

	// The click is still resolved against the displayed menu, so it reaches the
	// item the user actually saw.
	got := tray.endPopup(gamma.ID(), displayed)
	if got != gamma {
		t.Fatalf("click resolved to %v, want Gamma", got)
	}
	got.OnClick()
	if len(fired) != 1 || fired[0] != "gamma" {
		t.Fatalf("fired %v, want [gamma]", fired)
	}

	// Delta's own command ID never resolves through the old menu.
	if got := tray.menuState.cmd[delta.ID()]; got != delta {
		t.Fatalf("delta not current after popup closed: %v", got)
	}
	destroyMenu(tray.hmenu)
}

// TestSetMenu_QueuedWhilePopupOpen_AppliedOnNextOpen covers repeated rebuilds:
// only the newest queued menu survives, and it is published when the next popup
// opens rather than being lost.
func TestSetMenu_QueuedWhilePopupOpen_AppliedOnNextOpen(t *testing.T) {
	tray := newTestWin32Tray()

	first := NewMenu().Add("First", nil)
	menuA := NewMenu()
	menuA.Items = append(menuA.Items, first)
	if err := tray.SetMenu(menuA); err != nil {
		t.Fatalf("SetMenu A: %v", err)
	}
	displayedHMenu := tray.hmenu

	openPopupState(tray)

	// Two rebuilds arrive while the popup is open; the newer one wins.
	second := NewMenu().Add("Second", nil)
	menuB := NewMenu()
	menuB.Items = append(menuB.Items, second)
	if err := tray.SetMenu(menuB); err != nil {
		t.Fatalf("SetMenu B: %v", err)
	}
	third := NewMenu().Add("Third", nil)
	menuC := NewMenu()
	menuC.Items = append(menuC.Items, third)
	if err := tray.SetMenu(menuC); err != nil {
		t.Fatalf("SetMenu C: %v", err)
	}

	// The displayed menu keeps dispatching its own item while the rebuilds are
	// queued behind it.
	tray.menuMu.Lock()
	if tray.hmenu != displayedHMenu {
		tray.menuMu.Unlock()
		t.Fatal("displayed HMENU changed while queuing rebuilds")
	}
	if _, ok := tray.menuState.cmd[first.ID()]; !ok {
		tray.menuMu.Unlock()
		t.Fatal("displayed menu no longer dispatches its own item")
	}
	tray.menuMu.Unlock()

	// Publishing the queued menu happens at the start of the next popup.
	tray.menuMu.Lock()
	tray.applyPendingMenuLocked()
	state, hmenu, hasPending := tray.menuState, tray.hmenu, tray.hasPending
	tray.menuMu.Unlock()
	defer destroyMenu(hmenu)

	if hasPending {
		t.Error("queue flag still set after the queued menu was applied")
	}

	if _, ok := state.cmd[third.ID()]; !ok {
		t.Fatal("newest queued menu was not applied")
	}
	if _, ok := state.cmd[second.ID()]; ok {
		t.Error("superseded queued menu was applied")
	}
	if _, ok := state.cmd[first.ID()]; ok {
		t.Error("stale item still dispatches after the queued menu was applied")
	}
}

func TestUpdateItem_IgnoresItemsOutsideCurrentMenu(t *testing.T) {
	tray := newTestWin32Tray()

	shown := NewMenu().Add("Shown", nil)
	shownMenu := NewMenu()
	shownMenu.Items = append(shownMenu.Items, shown)
	if err := tray.SetMenu(shownMenu); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}

	other := NewMenu().Add("Other", nil)
	otherMenu := NewMenu()
	otherMenu.Items = append(otherMenu.Items, other)
	if err := tray.SetMenu(otherMenu); err != nil {
		t.Fatalf("SetMenu 2: %v", err)
	}
	hmenu := tray.hmenu
	defer destroyMenu(hmenu)

	// An item of the current menu is updated in place.
	other.Label = "Renamed"
	if err := tray.UpdateItem(other); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}
	if got, _ := getMenuItemInfo(t, hmenu, uintptr(other.ID()), false); got != "Renamed" {
		t.Errorf("current menu label = %q, want %q", got, "Renamed")
	}

	// An item that only belonged to the replaced menu has no native entry in
	// the current one, so updating it must be a no-op there.
	shown.Label = "Renamed too"
	if err := tray.UpdateItem(shown); err != nil {
		t.Fatalf("UpdateItem for dropped item: %v", err)
	}
	if _, ok := tray.menuState.owners[shown.ID()]; ok {
		t.Error("dropped item is still registered against the current menu")
	}
}

func TestUpdateItem_NoMenuRegistered_IsNoop(t *testing.T) {
	tray := newTestWin32Tray()

	if err := tray.SetMenu(nil); err != nil {
		t.Fatalf("SetMenu(nil): %v", err)
	}

	item := NewMenu().Add("Orphan", nil)
	if err := tray.UpdateItem(item); err != nil {
		t.Fatalf("UpdateItem without a menu: %v", err)
	}
}

func TestPopulateMenu_NilSubmenu_DoesNotShiftPositions(t *testing.T) {
	tray := newTestWin32Tray()

	root := NewMenu()
	root.Add("First", nil)
	broken := &MenuItem{id: newMenuItemID(), Label: "Broken", Type: MenuItemSubmenu} // Submenu == nil
	root.Items = append(root.Items, broken)
	sub := NewMenu()
	sub.Add("SubItem", nil)
	container := root.AddSubmenu("Options", sub)

	if err := tray.SetMenu(root); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	defer procDestroyMenu.Call(tray.hmenu)

	if _, ok := tray.menuState.pos[broken.ID()]; ok {
		t.Error("nil-submenu item should not be registered in pos map")
	}
	if _, ok := tray.menuState.owners[broken.ID()]; ok {
		t.Error("nil-submenu item should not be registered in owners map")
	}

	// Native layout: First(0), Options(1). The nil submenu appended nothing,
	// so later items must not have shifted positions.
	pos, ok := tray.menuState.pos[container.ID()]
	if !ok {
		t.Fatal("submenu container not registered in pos map")
	}
	if pos != 1 {
		t.Errorf("container position = %d, want 1", pos)
	}
}

// TestSetMenu_QueuedRemovalIsApplied covers a SetMenu that arrives while a popup
// is open and carries no menu at all: SetMenu(nil) and an empty menu are real
// requests to remove the menu, and they must not be mistaken for "nothing
// queued" when the popup returns.
func TestSetMenu_QueuedRemovalIsApplied(t *testing.T) {
	for _, test := range []struct {
		name string
		menu *Menu
	}{
		{name: "nil menu", menu: nil},
		{name: "empty menu", menu: NewMenu()},
	} {
		t.Run(test.name, func(t *testing.T) {
			tray := newTestWin32Tray()

			item := NewMenu().Add("Item", nil)
			menu := NewMenu()
			menu.Items = append(menu.Items, item)
			if err := tray.SetMenu(menu); err != nil {
				t.Fatalf("SetMenu: %v", err)
			}

			displayed := openPopupState(tray)
			displayedHMenu := displayed.hmenu

			if err := tray.SetMenu(test.menu); err != nil {
				t.Fatalf("queued SetMenu: %v", err)
			}

			// The displayed menu must be untouched while the popup is open.
			tray.menuMu.Lock()
			queued := tray.hasPending
			stillDisplayed := tray.hmenu
			tray.menuMu.Unlock()
			if !queued {
				t.Fatal("queued removal not recorded as pending")
			}
			if stillDisplayed != displayedHMenu {
				t.Fatalf("displayed HMENU changed while the popup was open: %#x -> %#x",
					displayedHMenu, stillDisplayed)
			}

			// The popup is dismissed: the queued removal must take effect.
			if got := tray.endPopup(0, displayed); got != nil {
				t.Fatalf("dismissed popup resolved to %v", got)
			}

			tray.menuMu.Lock()
			hmenu, state, pending := tray.hmenu, tray.menuState, tray.hasPending
			tray.menuMu.Unlock()

			if hmenu != 0 || state != nil {
				t.Errorf("menu was not removed: hmenu=%#x state=%v", hmenu, state)
			}
			if pending {
				t.Error("queue flag still set after the popup returned")
			}
		})
	}
}

// TestUpdateItem_AppliesToQueuedMenu covers an update that arrives between a
// queued SetMenu and its publish: the queued native menu was built from the
// state at SetMenu time, so the update has to be applied to it as well.
func TestUpdateItem_AppliesToQueuedMenu(t *testing.T) {
	tray := newTestWin32Tray()

	first := NewMenu().Add("First", nil)
	menuA := NewMenu()
	menuA.Items = append(menuA.Items, first)
	if err := tray.SetMenu(menuA); err != nil {
		t.Fatalf("SetMenu A: %v", err)
	}

	displayed := openPopupState(tray)

	second := NewMenu().Add("Second", nil)
	menuB := NewMenu()
	menuB.Items = append(menuB.Items, second)
	if err := tray.SetMenu(menuB); err != nil {
		t.Fatalf("SetMenu B: %v", err)
	}

	tray.menuMu.Lock()
	pendingHMenu := tray.pendingHMenu
	tray.menuMu.Unlock()
	if pendingHMenu == 0 {
		t.Fatal("no menu queued behind the popup")
	}

	// The update arrives while the popup is still open.
	second.Label = "Renamed"
	second.Disabled = true
	if err := tray.UpdateItem(second); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}

	// It must have landed on the queued native menu, not only on the state the
	// next SetMenu would start from.
	if got, state := getMenuItemInfo(t, pendingHMenu, uintptr(second.ID()), false); got != "Renamed" {
		t.Errorf("queued menu label = %q, want %q", got, "Renamed")
	} else if state&mfsDisabled == 0 {
		t.Error("queued menu item is not disabled")
	}

	// Publishing the queued menu keeps the updated state.
	tray.endPopup(0, displayed)

	tray.menuMu.Lock()
	published := tray.hmenu
	tray.menuMu.Unlock()
	if published != pendingHMenu {
		t.Fatalf("published menu = %#x, want the queued %#x", published, pendingHMenu)
	}
	if got, _ := getMenuItemInfo(t, published, uintptr(second.ID()), false); got != "Renamed" {
		t.Errorf("published menu label = %q, want %q", got, "Renamed")
	}
	destroyMenu(published)
}

// TestUpdateItem_AppliesToBothMenus covers an item that is part of the displayed
// menu and of the menu queued behind it: both native menus are updated.
func TestUpdateItem_AppliesToBothMenus(t *testing.T) {
	tray := newTestWin32Tray()

	shared := NewMenu().Add("Shared", nil)
	menuA := NewMenu()
	menuA.Items = append(menuA.Items, shared)
	if err := tray.SetMenu(menuA); err != nil {
		t.Fatalf("SetMenu A: %v", err)
	}

	displayed := openPopupState(tray)
	displayedHMenu := displayed.hmenu

	menuB := NewMenu()
	menuB.Items = append(menuB.Items, shared)
	if err := tray.SetMenu(menuB); err != nil {
		t.Fatalf("SetMenu B: %v", err)
	}

	tray.menuMu.Lock()
	pendingHMenu := tray.pendingHMenu
	tray.menuMu.Unlock()

	shared.Label = "Renamed"
	if err := tray.UpdateItem(shared); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}

	for name, hmenu := range map[string]uintptr{
		"displayed": displayedHMenu,
		"queued":    pendingHMenu,
	} {
		if got, _ := getMenuItemInfo(t, hmenu, uintptr(shared.ID()), false); got != "Renamed" {
			t.Errorf("%s menu label = %q, want %q", name, got, "Renamed")
		}
	}

	tray.endPopup(0, displayed)
	if got, _ := getMenuItemInfo(t, tray.hmenu, uintptr(shared.ID()), false); got != "Renamed" {
		t.Errorf("published menu label = %q, want %q", got, "Renamed")
	}
	destroyMenu(tray.hmenu)
}

// TestPopup_WindowDestroyedDuringPopup_FreesMenus covers WM_DESTROY arriving
// inside TrackPopupMenu's modal loop. The handler cannot free the tracked menu,
// so it has to be freed once the popup returns instead of leaking until the
// process exits.
func TestPopup_WindowDestroyedDuringPopup_FreesMenus(t *testing.T) {
	tray := newTestWin32Tray()

	item := NewMenu().Add("Item", nil)
	menuA := NewMenu()
	menuA.Items = append(menuA.Items, item)
	if err := tray.SetMenu(menuA); err != nil {
		t.Fatalf("SetMenu A: %v", err)
	}

	displayed := openPopupState(tray)
	displayedHMenu := displayed.hmenu

	other := NewMenu().Add("Other", nil)
	menuB := NewMenu()
	menuB.Items = append(menuB.Items, other)
	if err := tray.SetMenu(menuB); err != nil {
		t.Fatalf("SetMenu B: %v", err)
	}

	// What WM_DESTROY does: free everything that is not being tracked, drop the
	// state, and leave the tracked popup menu to finalizePopupLocked.
	tray.menuMu.Lock()
	pendingHMenu := tray.pendingHMenu
	tray.destroyed = true
	tray.hmenu, tray.menuState = 0, nil
	tray.pendingHMenu, tray.pendingMenu, tray.hasPending = 0, nil, false
	tray.menuMu.Unlock()
	destroyMenu(pendingHMenu)

	// TrackPopupMenu returns.
	tray.endPopup(0, displayed)

	tray.menuMu.Lock()
	hmenu, state := tray.hmenu, tray.menuState
	tray.menuMu.Unlock()
	if hmenu != 0 || state != nil {
		t.Errorf("destroyed tray still has a menu: hmenu=%#x state=%v", hmenu, state)
	}
	if isMenu(t, displayedHMenu) {
		t.Errorf("popup menu %#x outlived WM_DESTROY and the popup", displayedHMenu)
	}
}

// TestSetMenu_LargeCommandID covers item IDs above 0xFFFF. The 16-bit limit
// applies to the identifier WM_COMMAND carries in LOWORD(wParam), not to the
// menu identifier itself: AppendMenuW takes a UINT_PTR and
// TrackPopupMenu(TPM_RETURNCMD) returns the identifier, and this code never
// relies on WM_COMMAND.
func TestSetMenu_LargeCommandID(t *testing.T) {
	tray := newTestWin32Tray()

	// Advance the global item counter past the 16-bit range without building a
	// huge menu.
	for i := 0; i < 0x10000; i++ {
		newMenuItemID()
	}

	item := NewMenu().Add("Large", func() {})
	if item.ID() <= 0xFFFF {
		t.Fatalf("item ID = %#x, want > 0xFFFF", item.ID())
	}

	menu := NewMenu()
	menu.Items = append(menu.Items, item)
	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	hmenu := tray.hmenu
	defer destroyMenu(hmenu)

	// The native menu stored the full identifier.
	if got, _ := getMenuItemInfo(t, hmenu, uintptr(item.ID()), false); got != "Large" {
		t.Errorf("label = %q, want %q", got, "Large")
	}

	// And the click resolves through it.
	displayed := openPopupState(tray)
	if got := tray.endPopup(item.ID(), displayed); got != item {
		t.Errorf("click resolved to %v, want %v", got, item)
	}
}

// TestSetMenu_AfterDestroy_IsNoop covers a SetMenu that arrives after the
// message window is gone: the menu it builds can never be displayed, and the
// destroy path will not run again to free it.
func TestSetMenu_AfterDestroy_IsNoop(t *testing.T) {
	tray := newTestWin32Tray()

	initial := NewMenu()
	initial.Items = append(initial.Items, NewMenu().Add("Before", nil))
	if err := tray.SetMenu(initial); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	before := tray.hmenu

	// What WM_DESTROY leaves behind.
	tray.menuMu.Lock()
	tray.destroyed = true
	tray.hmenu, tray.menuState = 0, nil
	tray.menuMu.Unlock()
	destroyMenu(before)

	late := NewMenu()
	late.Items = append(late.Items, NewMenu().Add("Late", nil))
	if err := tray.SetMenu(late); err != nil {
		t.Fatalf("SetMenu after destroy: %v", err)
	}

	tray.menuMu.Lock()
	hmenu, state := tray.hmenu, tray.menuState
	tray.menuMu.Unlock()
	if hmenu != 0 || state != nil {
		t.Errorf("menu published after destroy: hmenu=%#x state=%v", hmenu, state)
	}
}

// TestPopup_DeferredMenusFreedWhenNothingQueued covers the re-entrant publish
// path, the only way retireHMenuLocked defers a handle: with nothing queued
// behind the popup, the deferred handles must still be released.
func TestPopup_DeferredMenusFreedWhenNothingQueued(t *testing.T) {
	tray := newTestWin32Tray()

	first := NewMenu().Add("First", nil)
	menuA := NewMenu()
	menuA.Items = append(menuA.Items, first)
	if err := tray.SetMenu(menuA); err != nil {
		t.Fatalf("SetMenu A: %v", err)
	}

	displayed := openPopupState(tray)
	displayedHMenu := displayed.hmenu

	// A re-entrant showContextMenu publishes a replacement while the popup is
	// still tracked, so the tracked menu has to outlive it.
	second := NewMenu().Add("Second", nil)
	menuB := NewMenu()
	menuB.Items = append(menuB.Items, second)
	if err := tray.SetMenu(menuB); err != nil {
		t.Fatalf("SetMenu B: %v", err)
	}

	tray.menuMu.Lock()
	pendingMenu, pendingHMenu := tray.pendingMenu, tray.pendingHMenu
	tray.pendingMenu, tray.pendingHMenu, tray.hasPending = nil, 0, false
	tray.publishMenuLocked(pendingMenu, pendingHMenu)
	deferred := len(tray.pendingDestroy)
	tray.menuMu.Unlock()

	if deferred == 0 {
		t.Fatal("tracked menu was not deferred")
	}

	// The popup returns with nothing queued: the deferred menu is no longer
	// reachable and must be freed, while the re-entrant publish stays current.
	tray.endPopup(0, displayed)

	tray.menuMu.Lock()
	current := tray.hmenu
	tray.menuMu.Unlock()

	if current != pendingHMenu {
		t.Fatalf("current menu = %#x, want the re-entrant publish %#x", current, pendingHMenu)
	}
	if isMenu(t, displayedHMenu) {
		t.Errorf("deferred popup menu %#x was not freed", displayedHMenu)
	}
	destroyMenu(current)
}

func TestWin32TraySetExternalID(t *testing.T) {
	tray := newTestWin32Tray()
	tray.SetExternalID("com.example.myapp")
	if tray.externalID != "com.example.myapp" {
		t.Errorf("externalID = %q, want %q", tray.externalID, "com.example.myapp")
	}
}

func TestTrayUIDFromID(t *testing.T) {
	idA1 := trayUIDFromID("com.example.app-a")
	idA2 := trayUIDFromID("com.example.app-a")
	idB := trayUIDFromID("com.example.app-b")

	if idA1 != idA2 {
		t.Errorf("trayUIDFromID is not deterministic: %#x != %#x", idA1, idA2)
	}
	if idA1 == 0 {
		t.Error("trayUIDFromID returned zero")
	}
	if idA1&0x80000000 == 0 {
		t.Errorf("trayUIDFromID = %#x, expected high bit set to avoid NewTrayID range", idA1)
	}
	if idA1 == idB {
		t.Errorf("distinct IDs produced same uID: %#x", idA1)
	}
}

func TestWin32ShowContextMenu_OpenCloseHooksAndOrdering(t *testing.T) {
	var callbacks Callbacks
	tray := NewPlatformTray(&callbacks).(*win32Tray)

	var events []string
	callbacks.SetOnMenuOpen(func() { events = append(events, "open") })
	callbacks.SetOnMenuClose(func() { events = append(events, "close") })

	// No menu attached: neither hook nor popup should run.
	tray.trackPopup = func(uintptr) uint32 {
		t.Fatal("trackPopup called when no menu is attached")
		return 0
	}
	tray.showContextMenu()
	if len(events) != 0 {
		t.Fatalf("events without menu = %v, want empty", events)
	}

	menu := NewMenu()
	action := menu.Add("Initial", func() { events = append(events, "click") })
	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	setMenuSnapshotUpdater(menu, tray)
	defer func() {
		tray.menuMu.Lock()
		h := tray.hmenu
		tray.menuMu.Unlock()
		destroyMenu(h)
	}()

	callbacks.SetOnMenuOpen(func() {
		// In-place item updates in OnMenuOpen must land on the HMENU before TrackPopupMenu.
		action.SetLabel("Updated")
		events = append(events, "open")
	})

	var labelAtPopup string
	tray.trackPopup = func(hmenu uintptr) uint32 {
		labelAtPopup, _ = getMenuItemInfo(t, hmenu, uintptr(action.ID()), false)
		events = append(events, "popup")
		return action.ID()
	}

	tray.showContextMenu()

	if labelAtPopup != "Updated" {
		t.Errorf("menu item label when popup opened = %q, want %q", labelAtPopup, "Updated")
	}
	want := []string{"open", "popup", "close", "click"}
	if len(events) != len(want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("events[%d] = %q, want %q (all: %v)", i, events[i], want[i], events)
		}
	}

	// Dismissing without selection (commandID == 0) still fires open and close.
	events = nil
	tray.trackPopup = func(uintptr) uint32 {
		events = append(events, "popup")
		return 0
	}
	tray.showContextMenu()
	wantDismiss := []string{"open", "popup", "close"}
	if len(events) != len(wantDismiss) {
		t.Fatalf("dismiss events = %v, want %v", events, wantDismiss)
	}
	for i := range wantDismiss {
		if events[i] != wantDismiss[i] {
			t.Fatalf("dismiss events[%d] = %q, want %q (all: %v)", i, events[i], wantDismiss[i], events)
		}
	}
}

func makeWin32TestPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test PNG: %v", err)
	}
	return buf.Bytes()
}

func overrideSystemDarkMode(t *testing.T, dark *bool) {
	t.Helper()
	prev := isSystemDarkMode
	isSystemDarkMode = func() bool { return *dark }
	t.Cleanup(func() {
		isSystemDarkMode = prev
	})
}

func TestThemeIconSelection(t *testing.T) {
	dark := false
	overrideSystemDarkMode(t, &dark)

	lightPNG := []byte("light")
	darkPNG := []byte("dark")

	tray := newTestWin32Tray()
	tray.iconData = lightPNG

	if got := tray.themeIcon(); !bytes.Equal(got, lightPNG) {
		t.Errorf("light mode without dark icon: got %q, want %q", got, lightPNG)
	}

	dark = true
	if got := tray.themeIcon(); !bytes.Equal(got, lightPNG) {
		t.Errorf("dark mode without dark icon: got %q, want %q", got, lightPNG)
	}

	tray.iconDark = darkPNG
	if got := tray.themeIcon(); !bytes.Equal(got, darkPNG) {
		t.Errorf("dark mode with dark icon: got %q, want %q", got, darkPNG)
	}

	dark = false
	if got := tray.themeIcon(); !bytes.Equal(got, lightPNG) {
		t.Errorf("light mode with dark icon: got %q, want %q", got, lightPNG)
	}
}

// TestSetIconKeepsDarkVariantInDarkMode verifies that calling SetIcon while
// Windows is in dark mode updates the stored light icon without replacing the
// active dark icon variant.
func TestSetIconKeepsDarkVariantInDarkMode(t *testing.T) {
	dark := true
	overrideSystemDarkMode(t, &dark)

	validLight := makeWin32TestPNG(t, color.RGBA{R: 255, A: 255})
	validDark := makeWin32TestPNG(t, color.RGBA{B: 255, A: 255})
	invalidPNG := []byte("not a png")

	tray := newTestWin32Tray()
	t.Cleanup(func() {
		if tray.hicon != 0 {
			_, _, _ = procDestroyIcon.Call(tray.hicon)
			tray.hicon = 0
		}
	})

	if err := tray.SetDarkModeIcon(validDark); err != nil {
		t.Fatalf("SetDarkModeIcon: %v", err)
	}

	// In dark mode with a dark icon set, SetIcon must apply the dark variant
	// (validDark) rather than the newly passed light bytes (invalidPNG), while
	// still storing the light bytes for when the system switches to light mode.
	if err := tray.SetIcon(invalidPNG); err != nil {
		t.Fatalf("SetIcon in dark mode tried to apply light bytes instead of dark variant: %v", err)
	}
	if tray.hicon == 0 {
		t.Fatal("SetIcon did not create an HICON")
	}
	if !bytes.Equal(tray.iconData, invalidPNG) {
		t.Errorf("stored iconData = %q, want %q", tray.iconData, invalidPNG)
	}

	// Switching to light mode must now apply the light variant: invalidPNG
	// fails conversion while validLight succeeds.
	dark = false
	if err := tray.SetIcon(invalidPNG); err == nil {
		t.Fatal("SetIcon in light mode succeeded with invalid PNG")
	}
	if err := tray.SetIcon(validLight); err != nil {
		t.Fatalf("SetIcon(validLight) in light mode: %v", err)
	}
}

func getMenuItemBitmap(t *testing.T, hmenu uintptr, uItem uintptr, byPosition bool) uintptr {
	t.Helper()
	var fByPosition uintptr
	if byPosition {
		fByPosition = 1
	}
	mii := menuItemInfoW{
		cbSize: uint32(unsafe.Sizeof(menuItemInfoW{})),
		fMask:  miimBitmap,
	}
	ret, _, _ := procGetMenuItemInfoW.Call(hmenu, uItem, fByPosition, uintptr(unsafe.Pointer(&mii)))
	if ret == 0 {
		t.Fatalf("GetMenuItemInfoW(MIIM_BITMAP) failed for hmenu=%#x uItem=%#x byPosition=%v", hmenu, uItem, byPosition)
	}
	return mii.hbmpItem
}

func TestMenuItemIcons_NativeReadbackAndCleanup(t *testing.T) {
	nrgba := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			nrgba.SetNRGBA(x, y, color.NRGBA{R: 255, A: 200})
		}
	}
	var redBuf bytes.Buffer
	if err := png.Encode(&redBuf, nrgba); err != nil {
		t.Fatalf("encode red test PNG: %v", err)
	}
	redPNG := redBuf.Bytes()
	bluePNG := makeWin32TestPNG(t, color.RGBA{B: 255, A: 255})

	// Verify premultiplied BGRA conversion directly.
	bgra, err := pngToPremultipliedBGRA(redPNG, 8, 8)
	if err != nil {
		t.Fatalf("pngToPremultipliedBGRA: %v", err)
	}
	if len(bgra) != 8*8*4 {
		t.Fatalf("bgra len = %d, want %d", len(bgra), 8*8*4)
	}
	// Red=255 with alpha=200 => premultiplied R=200, G=0, B=0, A=200.
	if bgra[0] != 0 || bgra[1] != 0 || bgra[2] != 200 || bgra[3] != 200 {
		t.Errorf("first pixel BGRA = %v, want [0 0 200 200]", bgra[:4])
	}

	tray := newTestWin32Tray()
	menu := NewMenu()
	normal := menu.AddWithIcon("Normal", redPNG, nil)
	checkbox := menu.AddCheckbox("Check", true, nil)
	checkbox.Icon = append([]byte(nil), redPNG...)
	sub := NewMenu()
	child := sub.AddWithIcon("Child", redPNG, nil)
	submenu := menu.AddSubmenu("Submenu", sub)
	submenu.Icon = append([]byte(nil), redPNG...)
	noIcon := menu.Add("NoIcon", nil)

	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	setMenuSnapshotUpdater(menu, tray)
	t.Cleanup(func() {
		tray.menuMu.Lock()
		h, state := tray.hmenu, tray.menuState
		tray.hmenu, tray.menuState = 0, nil
		tray.menuMu.Unlock()
		destroyMenu(h)
		freeMenuBitmaps(state)
	})

	tray.menuMu.Lock()
	hmenu := tray.hmenu
	state := tray.menuState
	tray.menuMu.Unlock()

	if h := getMenuItemBitmap(t, hmenu, uintptr(normal.ID()), false); h == 0 {
		t.Errorf("normal item hbmpItem is 0")
	}
	if h := getMenuItemBitmap(t, hmenu, uintptr(checkbox.ID()), false); h == 0 {
		t.Errorf("checkbox item hbmpItem is 0")
	}
	subPos := state.pos[submenu.ID()]
	subHbmp := getMenuItemBitmap(t, hmenu, uintptr(subPos), true)
	if subHbmp == 0 {
		t.Errorf("submenu container hbmpItem is 0")
	}
	if h := getMenuItemBitmap(t, state.owners[child.ID()], uintptr(child.ID()), false); h == 0 {
		t.Errorf("submenu child hbmpItem is 0")
	}
	if h := getMenuItemBitmap(t, hmenu, uintptr(noIcon.ID()), false); h != 0 {
		t.Errorf("noIcon item hbmpItem = %#x, want 0", h)
	}

	// Updating submenu container icon replaces the handle; same bytes keep it.
	submenu.SetIcon(redPNG)
	if got := getMenuItemBitmap(t, hmenu, uintptr(subPos), true); got != subHbmp {
		t.Errorf("SetIcon with identical bytes replaced HBITMAP: %#x -> %#x", subHbmp, got)
	}
	submenu.SetIcon(bluePNG)
	blueHbmp := getMenuItemBitmap(t, hmenu, uintptr(subPos), true)
	if blueHbmp == 0 || blueHbmp == subHbmp {
		t.Errorf("SetIcon(bluePNG) did not produce a new HBITMAP: old=%#x new=%#x", subHbmp, blueHbmp)
	}

	// Clearing icon removes bitmap from HMENU and owned map.
	submenu.SetIcon(nil)
	if got := getMenuItemBitmap(t, hmenu, uintptr(subPos), true); got != 0 {
		t.Errorf("SetIcon(nil) left hbmpItem = %#x, want 0", got)
	}
	if _, exists := state.bitmaps[submenu.ID()]; exists {
		t.Errorf("state.bitmaps still holds submenu entry after SetIcon(nil)")
	}
}
