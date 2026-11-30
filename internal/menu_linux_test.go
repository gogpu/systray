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

	updated, removed := menuItemUpdatePayload(7, item.snapshot())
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

	updated, removed = menuItemUpdatePayload(7, item.snapshot())
	if _, ok := updated[0].Props["icon-data"]; ok {
		t.Fatal("updated props still contain icon-data after clearing icon")
	}
	wantRemoved := []menuItemRemovedProps{{ID: 7, Props: []string{"icon-data"}}}
	if !reflect.DeepEqual(removed, wantRemoved) {
		t.Fatalf("removed = %+v, want %+v", removed, wantRemoved)
	}
}
