//go:build linux

package internal

import (
	"reflect"
	"testing"
)

func TestDBusMenuToggleProperties(t *testing.T) {
	t.Parallel()

	for _, itemType := range []MenuItemType{MenuItemCheckbox, MenuItemRadio} {
		for _, checked := range []bool{false, true} {
			menu := NewMenu()
			var item *MenuItem
			wantType := "checkmark"
			if itemType == MenuItemRadio {
				item = menu.AddRadio("Mode", checked, nil)
				wantType = "radio"
			} else {
				item = menu.AddCheckbox("Mode", checked, nil)
			}
			item.SetDisabled(true)
			props := (&dbusMenuService{}).itemProperties(item.snapshot())
			if got := props["toggle-type"].Value(); got != wantType {
				t.Errorf("type %d: toggle-type = %v, want %q", itemType, got, wantType)
			}
			wantState := int32(0)
			if checked {
				wantState = 1
			}
			if got := props["toggle-state"].Value(); got != wantState {
				t.Errorf("type %d checked %v: toggle-state = %v, want %d", itemType, checked, got, wantState)
			}
			if props["label"].Value() != "Mode" || props["enabled"].Value() != false {
				t.Errorf("label/enabled properties = %v", props)
			}
		}
	}
}

func TestDBusMenuShortcutProperties(t *testing.T) {
	t.Parallel()

	menu := NewMenu()
	items := []*MenuItem{
		menu.Add("Normal", nil),
		menu.AddCheckbox("Checkbox", false, nil),
		menu.AddRadio("Radio", true, nil),
		menu.AddSubmenu("Submenu", NewMenu()),
	}
	service := &dbusMenuService{}
	for _, item := range items {
		if props := service.itemProperties(item.snapshot()); props["shortcut"].Value() != nil {
			t.Errorf("type %d: unset shortcut must be omitted", item.Type)
		}
		item.SetShortcut("Control", "Shift", "m")
		props := service.itemProperties(item.snapshot())
		shortcut := props["shortcut"]
		if shortcut.Signature().String() != "aas" {
			t.Errorf("type %d: shortcut signature = %s, want aas", item.Type, shortcut.Signature())
		}
		want := [][]string{{"Control", "Shift", "m"}}
		if !reflect.DeepEqual(shortcut.Value(), want) {
			t.Errorf("type %d: shortcut = %v, want %v", item.Type, shortcut.Value(), want)
		}
		item.SetShortcut()
		if _, exists := service.itemProperties(item.snapshot())["shortcut"]; exists {
			t.Errorf("type %d: cleared shortcut must be omitted", item.Type)
		}
	}
}
