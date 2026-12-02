//go:build linux

package internal

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestLinuxTraySetExternalID(t *testing.T) {
	t.Parallel()

	tray := NewPlatformTray(&Callbacks{}).(*linuxTray)
	tray.SetExternalID("com.example.tray")
	if tray.externalID != "com.example.tray" {
		t.Errorf("externalID = %q, want %q", tray.externalID, "com.example.tray")
	}
}

func TestDBusMenuServiceEventLifecycle(t *testing.T) {
	t.Parallel()

	var opens, closes, clicks int
	item := NewMenu().Add("Open", func() { clicks++ })
	tray := &linuxTray{
		callbacks: &Callbacks{
			OnMenuOpen:  func() { opens++ },
			OnMenuClose: func() { closes++ },
		},
		menuItems: map[int32]*MenuItem{1: item},
	}
	svc := &dbusMenuService{tray: tray}

	// Root menu open/close events trigger callbacks.
	if err := svc.Event(0, "opened", dbus.Variant{}, 0); err != nil {
		t.Fatalf("Event(0, opened) returned error: %v", err)
	}
	if err := svc.Event(0, "closed", dbus.Variant{}, 0); err != nil {
		t.Fatalf("Event(0, closed) returned error: %v", err)
	}
	if opens != 1 || closes != 1 {
		t.Fatalf("opens=%d closes=%d, want 1, 1", opens, closes)
	}

	// Submenu open/close (id != 0) must not trigger root lifecycle callbacks.
	_ = svc.Event(1, "opened", dbus.Variant{}, 0)
	_ = svc.Event(1, "closed", dbus.Variant{}, 0)
	if opens != 1 || closes != 1 {
		t.Fatalf("non-root events triggered callbacks: opens=%d closes=%d", opens, closes)
	}

	// EventGroup forwards lifecycle and click events cleanly.
	errs, dbusErr := svc.EventGroup([]menuEvent{
		{ID: 0, EventID: "opened"},
		{ID: 1, EventID: "clicked"},
		{ID: 0, EventID: "closed"},
	})
	if dbusErr != nil || len(errs) != 0 {
		t.Fatalf("EventGroup returned (%v, %v), want empty error list", errs, dbusErr)
	}
	if opens != 2 || closes != 2 || clicks != 1 {
		t.Fatalf("after EventGroup: opens=%d closes=%d clicks=%d, want 2, 2, 1", opens, closes, clicks)
	}

	// Nil callbacks should not panic.
	nilSvc := &dbusMenuService{tray: &linuxTray{}}
	_ = nilSvc.Event(0, "opened", dbus.Variant{}, 0)
	_ = nilSvc.Event(0, "closed", dbus.Variant{}, 0)
}
