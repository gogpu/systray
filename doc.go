// Package systray provides a cross-platform system tray (notification area) library
// for Go applications. It supports Windows, macOS, and Linux with zero CGO dependencies.
//
// Key features:
//   - Multiple independent tray icons per application
//   - Context menus with nested submenus, checkboxes, radio groups, and separators
//   - Checkbox menu items toggle on click before their handler runs
//   - Menu lifecycle hooks (OnMenuOpen, OnMenuClose)
//   - OS-level notifications (balloon tips, notification center, D-Bus)
//   - Dark mode icon switching and macOS template images
//   - Builder pattern for fluent API
//
// Platform implementations:
//   - Windows: Shell_NotifyIconW via golang.org/x/sys/windows
//   - macOS: NSStatusBar/NSStatusItem via go-webgpu/goffi ObjC runtime
//   - Linux: StatusNotifierItem (SNI) via godbus/dbus D-Bus protocol
//
// Concurrency and callbacks:
//
// Every exported method on SystemTray, Menu, and MenuItem is safe for concurrent
// use from any goroutine. Click and tray callbacks run synchronously on the
// platform UI thread (Windows message loop, macOS main thread, Linux D-Bus
// dispatch) and must not block it; offload long-running work to a separate
// goroutine.
//
// Quick start:
//
//	tray, err := systray.New(nil)
//	if err != nil {
//		log.Fatal(err)
//	}
//	tray.SetIcon(iconPNG).SetTooltip("My App").SetMenu(menu).Show()
//
// Part of the GoGPU ecosystem: https://github.com/gogpu
package systray
