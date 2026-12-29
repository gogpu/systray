//go:build linux

package internal

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/godbus/dbus/v5"
)

// newTestLinuxTray builds a linuxTray with no D-Bus connection. SetMenu skips
// the LayoutUpdated emit when conn is nil, so the static menu bookkeeping can
// be exercised in isolation.
func newTestLinuxTray() *linuxTray {
	return &linuxTray{
		menuItems:  make(map[int32]*MenuItem),
		itemIDs:    make(map[uint32]int32),
		nextMenuID: 1,
	}
}

func TestLinuxMenuIDsStableAcrossRebuilds(t *testing.T) {
	tray := newTestLinuxTray()

	shared := NewMenu().Add("Shared", func() {})
	removed := NewMenu().Add("Removed", func() {})
	sub := NewMenu()
	subChild := sub.Add("Child", func() {})

	menuA := NewMenu()
	menuA.Items = append(menuA.Items, shared, removed)
	container := menuA.AddSubmenu("Sub", sub)

	if err := tray.SetMenu(menuA); err != nil {
		t.Fatalf("SetMenu A: %v", err)
	}

	sharedID := tray.itemIDs[shared.ID()]
	removedID := tray.itemIDs[removed.ID()]
	containerID := tray.itemIDs[container.ID()]
	childID := tray.itemIDs[subChild.ID()]
	if sharedID == 0 || removedID == 0 || containerID == 0 || childID == 0 {
		t.Fatalf("menu IDs not assigned: shared=%d removed=%d container=%d child=%d",
			sharedID, removedID, containerID, childID)
	}

	// Rebuild reusing the same MenuItem objects, dropping one and adding one.
	fresh := NewMenu().Add("Fresh", func() {})
	menuB := NewMenu()
	menuB.Items = append(menuB.Items, shared, container, fresh)

	if err := tray.SetMenu(menuB); err != nil {
		t.Fatalf("SetMenu B: %v", err)
	}

	if got := tray.itemIDs[shared.ID()]; got != sharedID {
		t.Errorf("shared item ID changed across rebuild: %d -> %d", sharedID, got)
	}
	if got := tray.itemIDs[container.ID()]; got != containerID {
		t.Errorf("submenu container ID changed across rebuild: %d -> %d", containerID, got)
	}
	if got := tray.itemIDs[subChild.ID()]; got != childID {
		t.Errorf("submenu child ID changed across rebuild: %d -> %d", childID, got)
	}
	if _, ok := tray.menuItems[removedID]; ok {
		t.Error("removed item is still dispatchable after rebuild")
	}

	// Core invariant: every current ID maps back to the item carrying it, so a
	// stale ID can never activate a different item.
	for id, item := range tray.menuItems {
		if tray.itemIDs[item.ID()] != id {
			t.Errorf("menuItems[%d] does not map back to item %d (aliasing)", id, item.ID())
		}
	}
}

// TestLinuxMenuEventStaleIDDoesNotAlias covers the reported bug shape: a
// rebuild replaces an item at the same position. Positional IDs would let the
// stale ID fire the replacement's callback; stable per-item IDs must drop it.
func TestLinuxMenuEventStaleIDDoesNotAlias(t *testing.T) {
	tray := newTestLinuxTray()
	svc := &dbusMenuService{tray: tray}

	var fired []string
	alpha := NewMenu().Add("Alpha", func() { fired = append(fired, "alpha") })
	beta := NewMenu().Add("Beta", func() { fired = append(fired, "beta") })
	gamma := NewMenu().Add("Gamma", func() { fired = append(fired, "gamma") })
	delta := NewMenu().Add("Delta", func() { fired = append(fired, "delta") })

	menuA := NewMenu()
	menuA.Items = append(menuA.Items, alpha, beta, gamma)
	if err := tray.SetMenu(menuA); err != nil {
		t.Fatalf("SetMenu A: %v", err)
	}
	staleID := tray.itemIDs[gamma.ID()]

	// "Gamma" is replaced by "Delta" in the same slot.
	menuB := NewMenu()
	menuB.Items = append(menuB.Items, alpha, beta, delta)
	if err := tray.SetMenu(menuB); err != nil {
		t.Fatalf("SetMenu B: %v", err)
	}

	if deltaID := tray.itemIDs[delta.ID()]; deltaID == staleID {
		t.Fatalf("new item reused the removed item's ID %d", staleID)
	}

	// A click resolved against the pre-rebuild menu must not fire Delta.
	if err := svc.Event(staleID, "clicked", dbus.Variant{}, 0); err != nil {
		t.Fatalf("Event(stale): %v", err)
	}
	if len(fired) != 0 {
		t.Fatalf("stale ID %d dispatched %v; want no dispatch", staleID, fired)
	}

	// A current ID still dispatches normally.
	if err := svc.Event(tray.itemIDs[alpha.ID()], "clicked", dbus.Variant{}, 0); err != nil {
		t.Fatalf("Event(current): %v", err)
	}
	if len(fired) != 1 || fired[0] != "alpha" {
		t.Fatalf("current ID dispatched %v, want [alpha]", fired)
	}
}

// TestLinuxDuplicateItemsGetUniqueIDs covers the same *MenuItem appearing more
// than once in one tree: dbusmenu requires the IDs in a layout to be unique,
// and every occurrence must still dispatch to that item.
func TestLinuxDuplicateItemsGetUniqueIDs(t *testing.T) {
	tray := newTestLinuxTray()

	var fired []string
	shared := NewMenu().Add("Shared", func() { fired = append(fired, "shared") })

	menu := NewMenu()
	menu.Items = append(menu.Items, shared, shared, shared)
	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}

	tray.mu.RLock()
	ids := make(map[int32]struct{})
	for id, item := range tray.menuItems {
		if item != shared {
			t.Errorf("ID %d maps to %v, want the shared item", id, item)
		}
		ids[id] = struct{}{}
	}
	tray.mu.RUnlock()

	if len(ids) != 3 {
		t.Fatalf("distinct dbus IDs = %d, want 3 (one per occurrence)", len(ids))
	}

	// Every occurrence dispatches to the item.
	svc := &dbusMenuService{tray: tray}
	for id := range ids {
		if err := svc.Event(id, "clicked", dbus.Variant{}, 0); err != nil {
			t.Fatalf("Event(%d): %v", id, err)
		}
	}
	if len(fired) != 3 {
		t.Fatalf("fired %v, want 3 dispatches", fired)
	}
}

func TestLinuxTraySetExternalID(t *testing.T) {
	tray := NewPlatformTray(nil).(*linuxTray)
	tray.busName = "org.kde.StatusNotifierItem-123-1"

	if got := tray.sniID(); got != tray.busName {
		t.Fatalf("default sniID() = %q, want %q", got, tray.busName)
	}

	tray.SetExternalID("com.example.myapp")
	if got := tray.sniID(); got != "com.example.myapp" {
		t.Errorf("sniID() after SetExternalID = %q, want %q", got, "com.example.myapp")
	}

	tray.SetExternalID("")
	if got := tray.sniID(); got != tray.busName {
		t.Errorf("sniID() after clearing external ID = %q, want %q", got, tray.busName)
	}
}

func TestLinuxTraySetItemIsMenu(t *testing.T) {
	tray := NewPlatformTray(nil).(*linuxTray)
	if tray.itemIsMenu {
		t.Fatal("default itemIsMenu = true, want false")
	}
	tray.SetItemIsMenu(true)
	if !tray.itemIsMenu {
		t.Error("itemIsMenu after SetItemIsMenu(true) = false, want true")
	}
	tray.SetItemIsMenu(false)
	if tray.itemIsMenu {
		t.Error("itemIsMenu after SetItemIsMenu(false) = true, want false")
	}
}

func TestAboutToShowReportsStaleLayout(t *testing.T) {
	t.Parallel()

	tray := newTestLinuxTray()
	sub := NewMenu()
	sub.Add("Child", nil)
	menu := NewMenu()
	container := menu.AddSubmenu("Sub", sub)
	plain := menu.Add("Plain", nil)

	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}

	subID := tray.itemIDs[container.ID()]
	plainID := tray.itemIDs[plain.ID()]
	if subID == 0 || plainID == 0 {
		t.Fatalf("menu IDs not assigned: sub=%d plain=%d", subID, plainID)
	}

	svc := &dbusMenuService{tray: tray}

	// Never served: the host must fetch the submenu.
	if stale, _ := svc.AboutToShow(subID); !stale {
		t.Fatal("first AboutToShow(submenu) = false, want true")
	}
	// The reply served it at the current revision; a second open is fresh.
	if stale, _ := svc.AboutToShow(subID); stale {
		t.Fatal("second AboutToShow(submenu) = true, want false")
	}

	// GetLayout marks the parent as served too.
	if _, _, err := svc.GetLayout(subID, 1, nil); err != nil {
		t.Fatalf("GetLayout: %v", err)
	}
	if stale, _ := svc.AboutToShow(subID); stale {
		t.Fatal("AboutToShow after GetLayout = true, want false")
	}

	// A rebuild bumps the revision: the layout is stale once, then fresh again.
	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu rebuild: %v", err)
	}
	if stale, _ := svc.AboutToShow(subID); !stale {
		t.Fatal("AboutToShow after rebuild = false, want true")
	}
	if stale, _ := svc.AboutToShow(subID); stale {
		t.Fatal("AboutToShow after rebuild, second call = true, want false")
	}

	// Non-submenu ids have no layout to refresh.
	if stale, _ := svc.AboutToShow(plainID); stale {
		t.Fatal("AboutToShow(plain item) = true, want false")
	}

	// GetLayout with depth 0 returns no children, so it serves nothing.
	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu rebuild 2: %v", err)
	}
	if _, _, err := svc.GetLayout(subID, 0, nil); err != nil {
		t.Fatalf("GetLayout depth 0: %v", err)
	}
	if stale, _ := svc.AboutToShow(subID); !stale {
		t.Fatal("AboutToShow after depth-0 GetLayout = false, want true (nothing was served)")
	}

	// AboutToShowGroup reports only the stale submenus and flags bad ids.
	updates, idErrors, _ := svc.AboutToShowGroup([]int32{subID, subID, plainID, 9999})
	if len(updates) != 0 {
		t.Errorf("AboutToShowGroup updates = %v, want none on a fresh layout", updates)
	}
	if len(idErrors) != 2 || idErrors[0] != plainID || idErrors[1] != 9999 {
		t.Errorf("AboutToShowGroup idErrors = %v, want [%d %d]", idErrors, plainID, 9999)
	}

	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu rebuild 3: %v", err)
	}
	updates, idErrors, _ = svc.AboutToShowGroup([]int32{subID, plainID})
	if len(updates) != 1 || updates[0] != subID {
		t.Errorf("AboutToShowGroup updates = %v, want [%d]", updates, subID)
	}
	if len(idErrors) != 1 || idErrors[0] != plainID {
		t.Errorf("AboutToShowGroup idErrors = %v, want [%d]", idErrors, plainID)
	}
}

func TestNotifyArgsCarryAppIcon(t *testing.T) {
	t.Parallel()

	tray := newTestLinuxTray()

	args := tray.notifyArgs("Title", "Body")
	if got := args[0]; got != "" {
		t.Errorf("default app_name = %v, want empty", got)
	}
	if got := args[2]; got != "" {
		t.Errorf("default app_icon = %v, want empty", got)
	}

	tray.SetAppName("My App")
	tray.SetAppIcon("com.example.app")

	args = tray.notifyArgs("Title", "Body")
	if got := args[0]; got != "My App" {
		t.Errorf("app_name = %v, want %q", got, "My App")
	}
	if got := args[2]; got != "com.example.app" {
		t.Errorf("app_icon = %v, want %q", got, "com.example.app")
	}
	if got := args[3]; got != "Title" {
		t.Errorf("summary = %v, want Title", got)
	}
	if got := args[4]; got != "Body" {
		t.Errorf("body = %v, want Body", got)
	}
	if got := args[7]; got != int32(-1) {
		t.Errorf("expire_timeout = %v, want -1", got)
	}

	tray.SetAppIcon("/usr/share/icons/app.png")
	if got := tray.notifyArgs("T", "M")[2]; got != "/usr/share/icons/app.png" {
		t.Errorf("app_icon path = %v, want the file path", got)
	}
}

func TestLinuxMenuOpenCloseEvents(t *testing.T) {
	tray := newTestLinuxTray()
	var callbacks Callbacks
	tray.callbacks = &callbacks

	var events []string
	callbacks.SetOnMenuOpen(func() { events = append(events, "open") })
	callbacks.SetOnMenuClose(func() { events = append(events, "close") })

	svc := &dbusMenuService{tray: tray}

	// No menu attached: root AboutToShow and Event(0, "closed") must not fire hooks.
	if _, err := svc.AboutToShow(0); err != nil {
		t.Fatalf("AboutToShow(0) without menu: %v", err)
	}
	if err := svc.Event(0, "closed", dbus.Variant{}, 0); err != nil {
		t.Fatalf("Event(0, closed) without menu: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("hooks fired without menu: %v", events)
	}

	sub := NewMenu()
	sub.Add("Child", nil)

	menu := NewMenu()
	status := menu.Add("Status: idle", nil)
	radioA := menu.AddRadio("mode", "A", nil)
	radioB := menu.AddRadio("mode", "B", nil)
	radioA.SetChecked(true)
	subContainer := menu.AddSubmenu("Sub", sub)
	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	setMenuSnapshotUpdater(menu, tray)
	subID := tray.itemIDs[subContainer.ID()]
	statusID := tray.itemIDs[status.ID()]

	iconBytes := []byte{0x89, 0x50, 0x4E, 0x47}
	callbacks.SetOnMenuOpen(func() {
		// Mutating existing items (including radio selection and icon state)
		// runs through updateItem -> buildItemUpdate (which acquires tray.mu)
		// and must not deadlock when triggered from AboutToShow.
		status.SetLabel("Status: open")
		status.SetIcon(iconBytes)
		radioB.SetChecked(true)
		events = append(events, "open")
	})

	// Submenu AboutToShow / closed events (id != 0) must not trigger root menu hooks.
	if _, err := svc.AboutToShow(subID); err != nil {
		t.Fatalf("AboutToShow(submenu): %v", err)
	}
	if err := svc.Event(subID, "closed", dbus.Variant{}, 0); err != nil {
		t.Fatalf("Event(submenu closed): %v", err)
	}
	// Post-open Event(0, "opened") is not used for OnMenuOpen.
	if err := svc.Event(0, "opened", dbus.Variant{}, 0); err != nil {
		t.Fatalf("Event(root opened): %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("non-root or Event(opened) triggered hooks: %v", events)
	}

	// Root AboutToShow(0) triggers OnMenuOpen before display; Event(0, "closed") triggers OnMenuClose.
	if _, err := svc.AboutToShow(0); err != nil {
		t.Fatalf("AboutToShow(root): %v", err)
	}
	if got := status.snapshot().label; got != "Status: open" {
		t.Errorf("status label after OnMenuOpen = %q, want %q", got, "Status: open")
	}
	tray.mu.RLock()
	hasIcon := tray.itemHasIcon[statusID]
	tray.mu.RUnlock()
	if !hasIcon {
		t.Error("buildItemUpdate lock path was not exercised during OnMenuOpen")
	}
	if radioA.IsChecked() || !radioB.IsChecked() {
		t.Errorf("radio selection after OnMenuOpen: A=%v B=%v, want false/true", radioA.IsChecked(), radioB.IsChecked())
	}
	if err := svc.Event(0, "closed", dbus.Variant{}, 0); err != nil {
		t.Fatalf("Event(root closed): %v", err)
	}

	// AboutToShowGroup triggers OnMenuOpen once when 0 is present (even if repeated)
	// and ignores submenu ids for the hook.
	if _, idErrors, err := svc.AboutToShowGroup([]int32{subID, 0, 0}); err != nil {
		t.Fatalf("AboutToShowGroup: %v", err)
	} else if len(idErrors) != 0 {
		t.Errorf("AboutToShowGroup idErrors = %v, want empty", idErrors)
	}

	// EventGroup forwards root closed and ignores submenu/opened events.
	idErrors, err := svc.EventGroup([]menuEvent{
		{ID: 0, EventID: "opened"},
		{ID: subID, EventID: "closed"},
		{ID: 0, EventID: "closed"},
	})
	if err != nil {
		t.Fatalf("EventGroup: %v", err)
	}
	if len(idErrors) != 0 {
		t.Errorf("EventGroup idErrors = %v, want empty", idErrors)
	}

	want := []string{"open", "close", "open", "close"}
	if len(events) != len(want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("events[%d] = %q, want %q (all: %v)", i, events[i], want[i], events)
		}
	}

	// Nil callbacks must be safe no-ops.
	tray.callbacks = nil
	if _, err := svc.AboutToShow(0); err != nil {
		t.Fatalf("AboutToShow(0, nil callbacks): %v", err)
	}
	if err := svc.Event(0, "closed", dbus.Variant{}, 0); err != nil {
		t.Fatalf("Event(closed, nil callbacks): %v", err)
	}
}

func TestLinuxMenuLifecycleDispatchSerialized(t *testing.T) {
	tray := newTestLinuxTray()
	var callbacks Callbacks
	tray.callbacks = &callbacks

	var active atomic.Int32
	var overlap atomic.Bool
	record := func() {
		if active.Add(1) > 1 {
			overlap.Store(true)
		}
		defer active.Add(-1)
		// Perform a small non-trivial operation to widen any race window.
		for i := 0; i < 64; i++ {
			_ = tray.hasMenu()
		}
	}

	menu := NewMenu()
	item := menu.Add("Run", record)
	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}
	itemID := tray.itemIDs[item.ID()]

	callbacks.SetOnMenuOpen(record)
	callbacks.SetOnMenuClose(record)

	svc := &dbusMenuService{tray: tray}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				switch (id + i) % 3 {
				case 0:
					_, _ = svc.AboutToShow(0)
				case 1:
					_ = svc.Event(0, "closed", dbus.Variant{}, 0)
				default:
					_ = svc.Event(itemID, "clicked", dbus.Variant{}, 0)
				}
			}
		}(g)
	}
	wg.Wait()

	if overlap.Load() {
		t.Fatal("Linux menu lifecycle / click callbacks overlapped concurrently")
	}
}
