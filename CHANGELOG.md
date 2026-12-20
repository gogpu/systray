# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.4.3] - 2026-12-20

### Added

- **macOS: `SetDarkModeIcon` switches the icon with the menu bar's light and dark appearance.** The tray observes the status item's `effectiveAppearance` and switches between the light and dark icons when the menu bar changes. Since macOS 11 the menu bar is translucent, so it follows the menu bar's actual appearance — which also depends on the desktop picture — rather than only the system Light/Dark setting. Template icons still take precedence, and `Hide`/`Show` restore the template and dark variants. By @dkess. ([#58](https://github.com/gogpu/systray/pull/58))

### Fixed

- **Windows: `SetDarkModeIcon` now switches the icon live when the system theme changes.** The tray's window was a message-only window (`HWND_MESSAGE`), which does not receive broadcast messages, so `WM_SETTINGCHANGE` with `"ImmersiveColorSet"` never arrived and the icon only updated after a restart; the broadcast `TaskbarCreated` was missed for the same reason, so the icon now also returns after an `explorer.exe` restart. The window is now a hidden top-level window with both messages allowed through UIPI. `SetIcon` called while in dark mode now keeps the dark variant instead of applying the light icon. By @dkess. ([#59](https://github.com/gogpu/systray/pull/59))
- **macOS: menu items set disabled are now greyed out and cannot be clicked.** `NSMenu` auto-enables its items by default (`autoenablesItems` is `YES`), which makes AppKit ignore `setEnabled:`, and the initial disabled state was never applied when the menu was built. Both are fixed, submenus included. By @dkess. ([#60](https://github.com/gogpu/systray/pull/60))
- **Linux: item icons are now emitted for checkbox, radio and submenu items.** Only normal items carried `icon-data` over D-Bus, so an icon set with `SetIcon` on those item types was lost; separators still ignore icons. By @miantiao-me. ([#85](https://github.com/gogpu/systray/pull/85))

## [0.4.2] - 2026-12-16

### Changed

- **Checkbox menu items toggle on click.** Clicking a checkbox item now flips its checked state before the click handler runs, on Windows, macOS and Linux, including items with no click handler set. Apps that toggled the state themselves in the callback should drop that workaround. By @mattkasun. ([#46](https://github.com/gogpu/systray/pull/46), [#45](https://github.com/gogpu/systray/issues/45))
- **deps:** goffi v0.6.9 → v0.6.10 — arm64 small composites aligned as each target's ABI requires, System V amd64 stack words kept across argument-block refills, and pooled by-reference struct copies on Windows amd64/arm64.

### Fixed

- **macOS: tray-level updates now run on the main thread.** `SetIcon`, `SetTemplateIcon`, `SetTooltip` and `SetMenu`, along with `Show`, `Hide`, `ShowNotification` and menu item updates, now run their AppKit work on the main thread through the pending-ops queue drained by `drainUpdates:`. `Remove` closes the queue before returning, so later updates have no effect and queued waiters are released, and the native cleanup runs once on the main thread. By @gregleonberg-brt. ([#56](https://github.com/gogpu/systray/pull/56), [#55](https://github.com/gogpu/systray/issues/55))

## [0.4.1] - 2026-12-15

### Added

- **Menu lifecycle hooks: `OnMenuOpen` and `OnMenuClose`.** Callbacks on the tray that run when the top-level context menu is about to open — before it is shown, so the hook can update existing items in place — and after it closes. Hooks may call the item setters (`SetLabel`, `SetChecked`, `SetDisabled`, `SetIcon`, `SetOnClick`) and must not call `SetMenu`, `Remove` or `Run`; passing `nil` clears the hook. On Windows and macOS `OnMenuClose` runs before the clicked item's handler; on Linux it is driven by the root `Event(0, "closed")` notification, which some minimal panels do not emit. Submenus and trays with no attached menu do not trigger the hooks. By @miantiao-me. ([#76](https://github.com/gogpu/systray/pull/76))

## [0.4.0] - 2026-12-14

### Added

- **`MenuItem.SetOnClick` and `MenuItem.InvokeClick`.** Replace an item's click handler at any time without rebuilding the menu; a click already dispatched may still run the previous handler. `InvokeClick` runs the click path synchronously on the caller's goroutine. All exported methods on `SystemTray`, `Menu` and `MenuItem` are safe for concurrent use, and callbacks run synchronously on the platform UI thread and must not block it. By @miantiao-me. ([#68](https://github.com/gogpu/systray/pull/68))
- **`SetAppIcon()`** — sets the `app_icon` sent with Linux D-Bus notifications: an icon theme name or a file path. Previously hardcoded as an empty string (no icon). An empty value keeps today's behaviour. ([#38](https://github.com/gogpu/systray/issues/38))
- **Radio menu items: `Menu.AddRadio(group, label, onClick)`.** Items in a named group render as native radio items: clicking one checks it, unchecks its group mates, and runs its handler. `SetChecked(true)` applies the same selection from code, and `InvokeClick` follows the click path. Windows, macOS and Linux. By @miantiao-me. ([#69](https://github.com/gogpu/systray/pull/69))

### Changed

- **Requires Go 1.27 or newer (was Go 1.25).** Go 1.25 is out of support since 1.27 shipped, 1.26 leaves the support window when 1.28 ships (~Feb 2027), and one supported version keeps the CI matrix honest. The root and tools modules declare `go 1.27.0`, and CI runs on 1.27.
- **`New` takes `*Options` and returns `(*SystemTray, error)`.** Passing `nil` uses the defaults. The error is the platform initialization failure, which was previously swallowed and returned a broken tray. `Options.ID` sets a stable tray identifier: the StatusNotifierItem `Id` on Linux, the basis for the `uID` on Windows, ignored on macOS; empty defaults to the executable's base name. Breaking: `systray.New()` becomes `systray.New(nil)`. By @miantiao-me. ([#70](https://github.com/gogpu/systray/pull/70))
- **deps:** goffi v0.6.3 → v0.6.9 — Go 1.27 floor; System V variadic AL fix (float and double variadic arguments to variadic C callees such as objc_msgSend); type-descriptor validation; arm64 struct layout and fakecgo spill-slot fixes.
- **deps:** godbus v5.2.2 → v5.2.4, x/sys v0.47.0 → v0.51.0.

### Fixed

- **Go memory handed to native code as `uintptr` is now kept alive and in place.** A `uintptr` holding a Go address is invisible to the GC and the stack copier; only a conversion written directly in a `syscall` / `x/sys/windows` `Call` argument list is protected. Windows: `MENUITEMINFOW.dwTypeData` (read by `SetMenuItemInfoW` through the struct) is now a typed pointer, so the menu label can no longer be collected during the call. macOS: the class name and method type encoding (`objc_allocateClassPair`, `class_addMethod`), the `NSString` UTF-8 bytes and the `NSData` source bytes are pinned with `runtime.Pinner` for the call, since goffi argument slots and the `msgSend` wrapper carry them as plain `uintptr`. A source-level guard test (`TestFFIPointersArePinned`) fails on any new unpinned case.
- **Windows: the tray tooltip now shows on hover.** With `NOTIFYICON_VERSION_4` the shell shows the standard tooltip only when `NIF_SHOWTIP` is set, and the tray never set it. By @AndyM1H. ([#47](https://github.com/gogpu/systray/pull/47))
- **Clicking a menu item could activate a different item's callback when `SetMenu` rebuilt the menu while it was open.** Every backend renumbered its native item IDs on each `SetMenu`, so a click resolved against the menu on screen was looked up in the replacement's map. Menu items now carry stable IDs, and a rebuild that arrives while a menu is displayed is queued and applied when the menu closes (Windows: when `TrackPopupMenu` returns; macOS: in `NSMenuDelegate`'s `menuDidClose:`). On macOS the click is resolved through the `NSMenuItem` AppKit sends, so it reaches the item of the menu it was tagged in even though `menuDidClose:` is delivered before the selected item's action. The displayed menu therefore keeps dispatching its own items for the whole interaction, and a stale ID can only ever resolve to the same item or to nothing — never to a different one. A `SetLabel`/`SetChecked`/`SetDisabled` that arrives while a rebuild is queued is applied to that rebuild as well, and a queued `SetMenu(nil)` removes the menu instead of being dropped. On Windows this also removes the destroy-while-tracked undefined behavior and the unsynchronized menu-state access. ([#39](https://github.com/gogpu/systray/issues/39))
- **Linux: a StatusNotifierWatcher starting after the application left the tray unregistered.** The watcher signals are now subscribed before the first registration, so a watcher that appears late is still noticed and the icon registers. By @miantiao-me. ([#65](https://github.com/gogpu/systray/pull/65))
- **Linux: clearing a menu item's icon left the old icon in place.** The removal is now announced in the `removed` list of `ItemsPropertiesUpdated`, and only when the item actually had an icon. By @miantiao-me. ([#67](https://github.com/gogpu/systray/pull/67))
- **A failed platform initialization now releases what was already created.** `Destroy` runs on a failed `Create`, and the closed Linux connection is cleared so setters after a successful `Create` and `Remove` no longer panic. By @miantiao-me. ([#66](https://github.com/gogpu/systray/pull/66))
- **Linux: submenus could open blank on hosts that cache the first layout.** `AboutToShow` always answered "nothing changed", so a host that fetched the shallow initial layout never re-fetched a submenu (i3bar and cinnamon with default settings both show it). It now reports a submenu's layout as stale once per menu revision change, and `AboutToShowGroup` lists the stale submenus. ([#48](https://github.com/gogpu/systray/issues/48), [#74](https://github.com/gogpu/systray/pull/74))

### Migration

`New` takes `*Options` and returns an error. Pass `nil` for the defaults, or `&systray.Options{ID: "my-tray"}` for a stable tray ID:

```go
// before
tray := systray.New()

// after
tray, err := systray.New(nil)
if err != nil {
    log.Fatal(err)
}
```

## [0.3.0] - 2026-08-30

### Added

- **`SetAppName()`** — configurable application name for Linux D-Bus notifications. Previously hardcoded as `"gogpu-systray"`. On Windows/macOS, the OS determines app identity automatically. Default: empty string (per D-Bus spec). ([#35](https://github.com/gogpu/systray/issues/35))
- **`SetMenu(nil)`** — pass nil to remove the current context menu. Previously panicked with nil pointer dereference. By @besmpl. ([#29](https://github.com/gogpu/systray/pull/29))

### Fixed

- **Multi-tray lifecycle:** destroying one tray no longer kills the event loop for all trays. `Run()` only exits when the last tray is removed. By @besmpl. ([#30](https://github.com/gogpu/systray/pull/30))
- **macOS: crash on tray creation before finishLaunching.** `NSStatusItem` created before `NSApplication finishLaunching` caused `CGSConnectionByID` assertion crash. Now `ensureNSApplicationLaunched()` is called in `Create()`. By @nange. ([#32](https://github.com/gogpu/systray/issues/32), [#33](https://github.com/gogpu/systray/pull/33))
- **Concurrent menu update race.** Platform backends read `MenuItem` fields (`Label`, `Checked`, `Disabled`) without holding `item.mu`. Now captures immutable snapshot under lock before dispatching to platform. By @besmpl. ([#31](https://github.com/gogpu/systray/pull/31))

## [0.2.8] - 2026-08-06

### Fixed

- **Windows: `SetLabel`/`SetDisabled` no-op for submenu container items.** Submenu containers use `MF_POPUP` in `AppendMenuW` — the ID slot carries the submenu `HMENU` handle, not a command ID. `populateMenu` now tracks position per item; `UpdateItem` resolves submenu containers via `SetMenuItemInfoW` with `fByPosition=TRUE`. By @nange. ([#25](https://github.com/gogpu/systray/issues/25), [#27](https://github.com/gogpu/systray/pull/27))

### Added

- `examples/dynamic-submenu` — demonstrates live submenu item and container label updates
- 5 Win32 integration tests with `GetMenuItemInfoW` native readback (by @nange)

## [0.2.7] - 2026-08-06

### Fixed

- **macOS: `SetLabel`/`SetChecked`/`SetDisabled` no-op for submenu items.** `applyItemUpdate` used `[NSMenu itemWithTag:]` which only searches the root menu — items inside submenus were silently dropped. Now stores `darwin.ID` (NSMenuItem handle) directly in `nsItems` map during `buildNSMenu`, including submenu containers. O(1) lookup replaces O(n) tag search. By @nange. ([#23](https://github.com/gogpu/systray/issues/23), [#24](https://github.com/gogpu/systray/pull/24))

## [0.2.6] - 2026-08-05

### Fixed

- **macOS: `Run()` never returning after `Remove()`.** `CFRunLoopStop` (v0.2.4-v0.2.5) did not work — `[NSApp run]` only re-checks the stop flag after processing a real event, and a `CFRunLoopStop` wake returns no event. Fix by @nange: `destroyOnMainThread` now posts an `NSEventTypeApplicationDefined` event via `[NSApp postEvent:atStart:YES]` after `[NSApp stop:]`. The event wakes the loop, which sees the stop flag and exits. Verified on macOS 26 (Apple Silicon). Removes unused CoreFoundation `CFRunLoopStop` FFI. ([#14](https://github.com/gogpu/systray/issues/14), [#21](https://github.com/gogpu/systray/pull/21))

## [0.2.5] - 2026-08-05

### Fixed

- **macOS: `Run()` exit attempt.** Call `[NSApp stop:]` + `CFRunLoopStop()` directly from `Destroy()` before `performSelectorOnMainThread`. Did not fully resolve — see v0.2.6.

## [0.2.4] - 2026-08-05

### Fixed

- **Windows: `Run()` still not exiting after `Remove()`.** The v0.2.3 fix deleted the tray from `trayRegistry` before posting `WM_CLOSE`, so the `WM_DESTROY` handler couldn't find the tray and never called `PostQuitMessage`. Now `Destroy()` only posts `WM_CLOSE`; all cleanup (registry, HICON, HMENU, `PostQuitMessage`) happens in the `WM_DESTROY` handler on the correct thread. ([#14](https://github.com/gogpu/systray/issues/14))
- **macOS: `Run()` still not exiting after `Remove()`.** `[NSApp stop:]` sets a flag but `[NSApp run]` only checks it after processing an event. Added `CFRunLoopStop()` via CoreFoundation FFI to immediately wake the blocked run loop (GLFW/SDL/Qt pattern). ([#14](https://github.com/gogpu/systray/issues/14))

## [0.2.3] - 2026-08-05

### Fixed

- **Windows: `tray.Remove()` from background goroutine failed.** `DestroyWindow` must be called from the thread that owns the HWND. Replaced with `PostMessage(WM_CLOSE)` which is thread-safe — `DefWindowProc` handles `WM_CLOSE` → `DestroyWindow` → `WM_DESTROY` → `PostQuitMessage` on the correct thread. ([#14](https://github.com/gogpu/systray/issues/14))
- **macOS: `tray.Remove()` from background goroutine crashed (SIGTRAP).** All AppKit calls (`removeStatusItem`, `release`, `stop`) must execute on the main thread. `Destroy()` now dispatches via `performSelectorOnMainThread` using a nil sentinel in the pending updates channel. ([#14](https://github.com/gogpu/systray/issues/14))

## [0.2.2] - 2026-08-05

### Fixed

- **Windows: submenu clicks dispatched to wrong callback.** `TrackPopupMenu` returned per-HMENU positional IDs (1,2,3 per submenu level), causing submenu items to invoke root-menu callbacks. Replaced with globally unique command IDs + flat `cmdItems` dispatch map across all menu levels. ([#12](https://github.com/gogpu/systray/issues/12))
- **Windows: `SetLabel`/`SetChecked`/`SetDisabled` had no effect on submenu items.** `SetMenuItemInfoW` searched only the root HMENU. Now stores per-item HMENU handle in `itemHMenus` map for correct submenu targeting. ([#13](https://github.com/gogpu/systray/issues/13))
- **Windows: `tray.Remove()` left process running.** `Run()` never returned because `DestroyWindow` posts `WM_DESTROY` but `GetMessage` only exits on `WM_QUIT`. Added `PostQuitMessage(0)` in `WM_DESTROY` handler. ([#14](https://github.com/gogpu/systray/issues/14))

### Added

- `MenuItem.IsChecked()` and `MenuItem.IsDisabled()` — thread-safe getters for current state. ([#15](https://github.com/gogpu/systray/issues/15))

### Changed

- **deps:** goffi v0.6.2 → v0.6.3

## [0.2.1] - 2026-07-28

### Fixed

- **macOS: crash on background goroutine menu updates.** `SetLabel()`, `SetChecked()`, `SetDisabled()`, `SetIcon()` called from a background goroutine crashed with `NSInternalInconsistencyException` ("modifying autolayout engine from background thread"). All AppKit mutations now dispatch to the main thread via `performSelectorOnMainThread:withObject:waitUntilDone:` (SDL pattern). ([#8 comment](https://github.com/gogpu/systray/issues/8#issuecomment-5101757207))

## [0.2.0] - 2026-07-27

### Added

- **Dynamic menu updates:** `MenuItem.SetLabel()`, `SetChecked()`, `SetDisabled()`, `SetIcon()` — update native menu items in-place without rebuilding the entire menu (Qt6 QAction pattern)
- **MenuItemUpdater interface** — optional platform interface for dispatching live menu updates
- **Windows:** `SetMenuItemInfoW` for in-place menu item updates (MIIM_STRING + MIIM_STATE)
- **macOS:** `NSMenuItem` setTitle/setState/setEnabled via `itemWithTag:` lookup
- **Linux:** D-Bus `ItemsPropertiesUpdated` signal for individual menu item property changes

### Fixed

- **macOS multi-tray:** replace global `activeTray` singleton with per-instance `trayRegistryMap` keyed by ObjC target — each tray now correctly receives its own callbacks ([#7](https://github.com/gogpu/systray/issues/7))
- **Linux multi-tray:** use `dbus.ConnectSessionBus()` (private connection per tray) instead of shared singleton, and unique `PID-{trayID}` bus name suffix per SNI spec ([#7](https://github.com/gogpu/systray/issues/7))

### Changed

- **Breaking:** `Menu.Add()`, `AddCheckbox()`, `AddSubmenu()`, `AddWithIcon()` now return `*MenuItem` instead of `*Menu` — enables dynamic updates on the returned item handle ([#8](https://github.com/gogpu/systray/issues/8))
- `Menu.AddSeparator()` still returns `*Menu` for chaining (separators don't need dynamic updates)
- **deps:** goffi v0.6.0 → v0.6.2

## [0.1.2] - 2026-07-12

### Changed

- **deps:** goffi v0.5.5 → v0.6.0 — `CallFunction` returns `(syscall.Errno, error)`, assembly-level errno capture. 10 call sites migrated in darwin/objc.go.
- **deps:** golang.org/x/sys v0.46.0 → v0.47.0

## [0.1.1] - 2026-06-25

### Changed

- **deps:** goffi v0.5.3 → v0.5.5 (CGO_ENABLED=1 coexistence, zero-alloc FFI, ABI-safe structs)
- **deps:** godbus/dbus v5.1.0 → v5.2.2

## [0.1.0] - 2026-04-30

### Added

- **Windows:** Shell_NotifyIconW system tray with context menus, balloon notifications, dark mode auto-switching, explorer crash recovery
- **macOS:** NSStatusBar/NSStatusItem via goffi ObjC runtime, template icons, NSMenu, NSUserNotification
- **Linux:** D-Bus StatusNotifierItem (SNI) via godbus, com.canonical.dbusmenu menus, org.freedesktop.Notifications, watcher re-registration
- Public API with builder pattern: SystemTray, Menu, MenuItem
- Multiple tray icons per application
- Click, double-click, right-click event handlers
- Run() message loop for standalone usage
- 72 tests, 84% public API coverage

[Unreleased]: https://github.com/gogpu/systray/compare/v0.4.3...HEAD
[0.4.3]: https://github.com/gogpu/systray/compare/v0.4.2...v0.4.3
[0.4.2]: https://github.com/gogpu/systray/compare/v0.4.1...v0.4.2
[0.4.1]: https://github.com/gogpu/systray/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/gogpu/systray/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/gogpu/systray/compare/v0.2.8...v0.3.0
[0.2.8]: https://github.com/gogpu/systray/compare/v0.2.7...v0.2.8
[0.2.7]: https://github.com/gogpu/systray/compare/v0.2.6...v0.2.7
[0.2.6]: https://github.com/gogpu/systray/compare/v0.2.5...v0.2.6
[0.2.5]: https://github.com/gogpu/systray/compare/v0.2.4...v0.2.5
[0.2.4]: https://github.com/gogpu/systray/compare/v0.2.3...v0.2.4
[0.2.3]: https://github.com/gogpu/systray/compare/v0.2.2...v0.2.3
[0.2.2]: https://github.com/gogpu/systray/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/gogpu/systray/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/gogpu/systray/compare/v0.1.2...v0.2.0
[0.1.2]: https://github.com/gogpu/systray/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/gogpu/systray/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/gogpu/systray/releases/tag/v0.1.0
