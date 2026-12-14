//go:build linux

package internal

import (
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
				item = menu.AddRadio("mode", "Mode", nil)
				item.SetChecked(checked)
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
