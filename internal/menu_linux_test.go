//go:build linux

package internal

import (
	"reflect"
	"testing"
)

func TestMenuItemUpdatePayloadIconRemoval(t *testing.T) {
	t.Parallel()

	item := NewMenu().Add("Item", nil)
	item.SetIcon([]byte{0x89, 0x50, 0x4e, 0x47})

	updated, removed := menuItemUpdatePayload(7, item.snapshot(), false)
	if len(updated) != 1 || updated[0].ID != 7 {
		t.Fatalf("updated = %+v, want single entry for ID 7", updated)
	}
	if _, ok := updated[0].Props["icon-data"]; !ok {
		t.Fatal("updated props missing icon-data when icon is set")
	}
	if len(removed) != 0 {
		t.Fatalf("removed = %+v, want empty when icon is set", removed)
	}

	item.SetIcon(nil)

	updated, removed = menuItemUpdatePayload(7, item.snapshot(), true)
	if _, ok := updated[0].Props["icon-data"]; ok {
		t.Fatal("updated props still contain icon-data after clearing icon")
	}
	wantRemoved := []menuItemRemovedProps{{ID: 7, Props: []string{"icon-data"}}}
	if !reflect.DeepEqual(removed, wantRemoved) {
		t.Fatalf("removed = %+v, want %+v", removed, wantRemoved)
	}

	// Clearing or updating an item that did not have an icon emits no removal.
	_, removed = menuItemUpdatePayload(7, item.snapshot(), false)
	if len(removed) != 0 {
		t.Fatalf("removed = %+v, want empty when hadIcon is false", removed)
	}
}

func TestLinuxTrayBuildItemUpdateTracksIconState(t *testing.T) {
	t.Parallel()

	tray := newTestLinuxTray()
	png := []byte{0x89, 0x50, 0x4e, 0x47}

	menu := NewMenu()
	plain := menu.Add("Plain", nil)
	withInitialIcon := menu.AddWithIcon("Initial", png, nil)
	if err := tray.SetMenu(menu); err != nil {
		t.Fatalf("SetMenu: %v", err)
	}

	plainID := tray.itemIDs[plain.ID()]
	initialID := tray.itemIDs[withInitialIcon.ID()]

	// 1. Updating a never-iconed item does not emit removed icon-data.
	plain.SetLabel("Plain Updated")
	_, removed, ok := tray.buildItemUpdate(plain.snapshot())
	if !ok {
		t.Fatal("buildItemUpdate returned ok=false for registered plain item")
	}
	if len(removed) != 0 {
		t.Fatalf("plain item SetLabel removed = %+v, want empty", removed)
	}

	// 2. Setting an icon dynamically, then clearing it, emits removal once.
	plain.SetIcon(png)
	updated, removed, ok := tray.buildItemUpdate(plain.snapshot())
	if !ok {
		t.Fatal("buildItemUpdate returned ok=false after SetIcon")
	}
	if _, hasIcon := updated[0].Props["icon-data"]; !hasIcon {
		t.Fatal("updated props missing icon-data after SetIcon")
	}
	if len(removed) != 0 {
		t.Fatalf("removed = %+v, want empty when setting icon", removed)
	}

	plain.SetIcon(nil)
	_, removed, ok = tray.buildItemUpdate(plain.snapshot())
	if !ok {
		t.Fatal("buildItemUpdate returned ok=false after clearing icon")
	}
	wantPlainRemoved := []menuItemRemovedProps{{ID: plainID, Props: []string{"icon-data"}}}
	if !reflect.DeepEqual(removed, wantPlainRemoved) {
		t.Fatalf("removed = %+v, want %+v", removed, wantPlainRemoved)
	}

	// A subsequent non-icon update must not re-emit icon-data removal.
	plain.SetLabel("Plain Again")
	_, removed, ok = tray.buildItemUpdate(plain.snapshot())
	if !ok {
		t.Fatal("buildItemUpdate returned ok=false after second SetLabel")
	}
	if len(removed) != 0 {
		t.Fatalf("subsequent SetLabel removed = %+v, want empty", removed)
	}

	// 3. Item that already had an icon at SetMenu time emits removal when cleared.
	withInitialIcon.SetIcon(nil)
	_, removed, ok = tray.buildItemUpdate(withInitialIcon.snapshot())
	if !ok {
		t.Fatal("buildItemUpdate returned ok=false for initial-icon item")
	}
	wantInitialRemoved := []menuItemRemovedProps{{ID: initialID, Props: []string{"icon-data"}}}
	if !reflect.DeepEqual(removed, wantInitialRemoved) {
		t.Fatalf("initial-icon item removed = %+v, want %+v", removed, wantInitialRemoved)
	}

	// 4. Rebuilding the menu prunes icon tracking for removed items.
	withInitialIcon.SetIcon(png)
	_, _, _ = tray.buildItemUpdate(withInitialIcon.snapshot())
	if !tray.itemHasIcon[initialID] {
		t.Fatal("expected initialID to be tracked in itemHasIcon")
	}
	if err := tray.SetMenu(NewMenu()); err != nil {
		t.Fatalf("SetMenu empty: %v", err)
	}
	if len(tray.itemHasIcon) != 0 {
		t.Fatalf("itemHasIcon = %+v, want empty after menu rebuild drops all items", tray.itemHasIcon)
	}
}

func TestDBusMenuItemPropertiesIconDataForNonNormalItems(t *testing.T) {
	t.Parallel()

	svc := &dbusMenuService{}
	png := []byte{0x89, 0x50, 0x4e, 0x47}
	menu := NewMenu()

	checkbox := menu.AddCheckbox("Check", true, nil)
	checkbox.SetIcon(png)

	radio := menu.AddRadio("group", "Radio", nil)
	radio.SetIcon(png)

	sub := menu.AddSubmenu("Sub", NewMenu())
	sub.SetIcon(png)

	sep := menu.AddSeparator()
	sep.SetIcon(png)

	for _, tc := range []struct {
		name     string
		item     *MenuItem
		wantIcon bool
	}{
		{"checkbox", checkbox, true},
		{"radio", radio, true},
		{"submenu", sub, true},
		{"separator", sep, false},
	} {
		props := svc.itemProperties(tc.item.snapshot())
		v, ok := props["icon-data"]
		if ok != tc.wantIcon {
			t.Fatalf("%s: has icon-data = %v, want %v", tc.name, ok, tc.wantIcon)
		}
		if tc.wantIcon && !reflect.DeepEqual(v.Value(), png) {
			t.Fatalf("%s: icon-data = %v, want %v", tc.name, v.Value(), png)
		}
	}
}
