# Roadmap

> **Pure Go system tray library for Windows, macOS, and Linux**

---

## Current State: v0.4.3

All three platforms implemented and production-ready:

- **Windows** — Shell_NotifyIconW, context menus, balloon notifications, dark mode auto-switching, explorer crash recovery, dynamic menu updates via SetMenuItemInfoW
- **macOS** — NSStatusBar/NSStatusItem via goffi ObjC runtime, template icons, `SetDarkModeIcon` for light and dark menu bars, NSMenu (disabled items greyed out), NSUserNotification, per-instance callback routing, dynamic menu updates via NSMenuItem setTitle/setState/setEnabled, tray-level updates and Remove dispatched through a main-thread queue
- **Linux** — D-Bus StatusNotifierItem (SNI) via godbus, com.canonical.dbusmenu, org.freedesktop.Notifications, watcher re-registration, private D-Bus connection per tray, ItemsPropertiesUpdated for dynamic updates, item `icon-data` on checkbox, radio and submenu items, notification app_name/app_icon
- **Public API** — `New(*Options) (*SystemTray, error)` with a stable tray ID, multiple trays, click/double-click/right-click handlers, checkbox and radio menu items (`AddCheckbox`, `AddRadio(group, …)`; clicking a checkbox toggles it before the handler runs), item icons, submenus, dynamic updates (`SetLabel`, `SetChecked`, `SetDisabled`, `SetIcon`, `SetOnClick`, `InvokeClick`), menu lifecycle hooks (`OnMenuOpen`, `OnMenuClose`), thread-safe from any goroutine with callbacks on the platform UI thread
- **152 tests** (host build) with **96% coverage** of the public package

### Release History

| Version | Date | Key Changes |
|---------|------|-------------|
| **v0.4.3** | 2026-12-20 | macOS `SetDarkModeIcon` for light and dark menu bars (#58, by @dkess), Windows `SetDarkModeIcon` switches live on theme changes (#59, by @dkess), macOS `SetDisabled` respected (#60, by @dkess), Linux item icons for checkbox, radio and submenu items (#85, by @miantiao-me) |
| **v0.4.2** | 2026-12-16 | macOS tray-level updates on the main thread (#56, by @gregleonberg-brt), checkbox items toggle on click (#46, by @mattkasun), goffi v0.6.10 |
| **v0.4.1** | 2026-12-15 | Menu lifecycle hooks: `OnMenuOpen` and `OnMenuClose` ([#76](https://github.com/gogpu/systray/pull/76), by @miantiao-me) |
| **v0.4.0** | 2026-12-14 | Go 1.27 floor, goffi v0.6.9, `New(*Options)` returning an error and taking a stable ID (breaking), radio menu items, `SetOnClick`/`InvokeClick` and the thread-safety contract, `SetAppIcon`, Linux AboutToShow fix, stable-ID click dispatch, FFI pointer pinning |
| **v0.3.0** | 2026-08-30 | SetAppName (#35), SetMenu(nil) (#29), multi-tray lifecycle (#30), macOS CGS crash (#33), race fix (#31) |
| **v0.2.8** | 2026-08-06 | Windows submenu container UpdateItem: position-based lookup (PR #27 by @nange) |
| **v0.2.7** | 2026-08-06 | macOS submenu UpdateItem: nsItems map replaces itemWithTag (PR #24 by @nange) |
| **v0.2.6** | 2026-08-05 | macOS Run() exit: PostAppDefinedEvent (PR #21 by @nange) |
| **v0.2.5** | 2026-08-05 | macOS Run() exit attempt: stop+CFRunLoopStop |
| **v0.2.4** | 2026-08-05 | Fix Run() exit: Windows WM_DESTROY cleanup ordering, macOS CFRunLoopStop wake |
| **v0.2.3** | 2026-08-05 | Fix Destroy() from background goroutine (Windows PostMessage, macOS main thread dispatch) |
| **v0.2.2** | 2026-08-05 | Fix Windows submenu dispatch, UpdateItem on submenus, Run() exit; IsChecked/IsDisabled getters |
| **v0.2.1** | 2026-07-28 | Fix macOS crash on background goroutine menu updates (main thread dispatch) |
| **v0.2.0** | 2026-07-27 | Multi-tray fix (macOS/Linux), dynamic menu updates, breaking API (Add returns *MenuItem) |
| **v0.1.2** | 2026-07-12 | deps: goffi v0.6.0, x/sys v0.47.0 |
| **v0.1.1** | 2026-06-25 | deps: goffi v0.5.5, godbus v5.2.2 |
| **v0.1.0** | 2026-04-30 | Initial release — all 3 platforms, menus, notifications, dark mode, 72 tests |

---

## Upcoming

Open work and planned features; pending contributor PRs are listed by issue/PR number.

- macOS: keep the status item alive inside host applications (#49; PR #50)
- macOS: dispatch double-click callbacks (#41; PR #42)
- Menu accelerators (shortcut metadata)
- Notification actions (buttons, reply field) and notification images
- Tray icon animation, accessibility — screen reader support for tray menus
- Linux: X11 XEmbed fallback for legacy DEs without SNI
- Windows: GUID-based icon identification, balloon notification callbacks
- SVG icon support, HiDPI icon handling
- gogpu integration: lifecycle-managed tray and shared message loop

### v1.0.0 — Stable API

- [ ] API freeze
- [ ] awesome-go submission
- [ ] Comprehensive documentation
- [ ] 90%+ coverage
- [ ] Security audit

---

## Architecture

```
systray.go / menu.go           Public API (delegation wrappers)
internal/tray.go                Core state management
internal/platform.go            PlatformTray interface
internal/platform_windows.go    Win32 Shell_NotifyIconW
internal/platform_darwin.go     macOS NSStatusBar via goffi
internal/platform_linux.go      D-Bus StatusNotifierItem
internal/darwin/objc.go         ObjC runtime wrapper
```

Follows Qt6 `QPlatformSystemTrayIcon` three-layer pattern.

---

## Part of the GoGPU Ecosystem

| Library | Purpose |
|:--------|:--------|
| [gogpu](https://github.com/gogpu/gogpu) | Application framework, windowing |
| [wgpu](https://github.com/gogpu/wgpu) | Pure Go WebGPU |
| [naga](https://github.com/gogpu/naga) | Shader compiler |
| [gg](https://github.com/gogpu/gg) | 2D graphics |
| [ui](https://github.com/gogpu/ui) | GUI toolkit |
| **[systray](https://github.com/gogpu/systray)** | **System tray (this library)** |
