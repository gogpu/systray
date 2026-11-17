<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/gogpu/.github/main/assets/logo.png">
    <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/gogpu/.github/main/assets/logo.png">
    <img src="https://raw.githubusercontent.com/gogpu/.github/main/assets/logo.png" alt="GoGPU Logo" width="100" />
  </picture>
</p>

<h1 align="center">systray</h1>

<p align="center">
  <strong>Pure Go system tray library for Windows, macOS, and Linux</strong><br>
  Zero CGO. Cross-platform. Multiple trays. Context menus. Notifications.
</p>

<p align="center">
  <a href="https://github.com/gogpu/systray/actions"><img src="https://github.com/gogpu/systray/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://app.codecov.io/gh/gogpu/systray"><img src="https://codecov.io/gh/gogpu/systray/branch/main/graph/badge.svg" alt="Coverage"></a>
  <a href="https://pkg.go.dev/github.com/gogpu/systray"><img src="https://pkg.go.dev/badge/github.com/gogpu/systray.svg" alt="Go Reference"></a>
  <a href="https://goreportcard.com/report/github.com/gogpu/systray"><img src="https://goreportcard.com/badge/github.com/gogpu/systray" alt="Go Report Card"></a>
  <a href="https://github.com/gogpu/systray/blob/main/LICENSE"><img src="https://img.shields.io/badge/License-MIT-yellow.svg" alt="License"></a>
  <a href="https://github.com/gogpu/systray"><img src="https://img.shields.io/badge/Pure_Go-Zero_CGO-brightgreen" alt="Zero CGO"></a>
</p>

**Requirements:** Go 1.27 or newer

---

## Features

- **Pure Go** — zero CGO on all platforms. Single binary, easy cross-compilation
- **Multiple trays** — create as many tray icons as you need
- **Context menus** — nested menus with checkboxes, radio groups, separators, icons, and submenus
- **Menu lifecycle hooks** — callbacks before the context menu opens and after it closes
- **Notifications** — balloon tips (Windows), notification center (macOS), D-Bus notifications (Linux)
- **Dark mode** — automatic icon switching for light/dark themes (Windows) and light/dark menu bars (macOS)
- **Template icons** — macOS-native monochrome icons that adapt to system theme
- **Builder pattern** — fluent API for clean, readable code
- **Message loop** — built-in `Run()` blocks and pumps the platform event loop
- **Standalone** — no dependency on gogpu framework. Use in any Go application

## Platform Implementation

| Platform | API | Dependency | Status |
|:---------|:----|:-----------|:------:|
| **Windows** | `Shell_NotifyIconW` (shell32.dll) | `golang.org/x/sys/windows` | Implemented |
| **macOS** | `NSStatusBar` / `NSStatusItem` (AppKit) | `github.com/go-webgpu/goffi` | Implemented |
| **Linux** | StatusNotifierItem (D-Bus SNI) | `github.com/godbus/dbus/v5` | Implemented |

All platform implementations use Pure Go FFI — no C compiler required.

## Installation

```bash
go get github.com/gogpu/systray
```

## Quick Start

```go
package main

import (
    "fmt"
    "os"

    "github.com/gogpu/systray"
)

func main() {
    tray, err := systray.New(nil)
    if err != nil {
        fmt.Println("error:", err)
        os.Exit(1)
    }

    // Build context menu
    menu := systray.NewMenu()
    menu.Add("Hello", func() { fmt.Println("Hello clicked!") })
    menu.Add("Show Notification", func() {
        tray.ShowNotification("My App", "Hello from systray!")
    })
    menu.AddSeparator()
    menu.AddCheckbox("Check me", false, func() { fmt.Println("Toggled") })
    menu.AddSeparator()
    menu.Add("Quit", func() {
        tray.Remove()
        os.Exit(0)
    })

    // Configure and show
    tray.SetIcon(iconPNG).
        SetTooltip("My Application").
        SetMenu(menu)
    tray.OnClick(func() { fmt.Println("Left click!") })
    tray.Show()

    // Run the platform message loop (blocks until Quit)
    if err := tray.Run(); err != nil {
        fmt.Println("error:", err)
    }
}
```

## API Reference

### SystemTray

```go
// Create and lifecycle
tray, err := systray.New(nil)      // Create a new system tray icon (pass &systray.Options{...} to configure)
tray.Show()                        // Show tray icon
tray.Hide()                        // Hide tray icon (without removing)
tray.Run()                         // Block and pump the platform message loop
tray.Remove()                      // Destroy tray icon and release resources

// Icon management
tray.SetIcon(png []byte)           // Set tray icon (PNG format)
tray.SetDarkModeIcon(png []byte)   // Auto-switch in dark mode (Windows, macOS)
tray.SetTemplateIcon(png []byte)   // macOS template image (monochrome)

// Text and menu
tray.SetTooltip(text string)       // Hover tooltip
tray.SetMenu(menu *Menu)           // Attach context menu (nil removes it)

// Events
tray.OnClick(fn func())            // Left click handler
tray.OnDoubleClick(fn func())      // Double click handler
tray.OnRightClick(fn func())       // Right click handler
tray.OnMenuOpen(fn func())         // Called before the context menu opens
tray.OnMenuClose(fn func())        // Called after the context menu closes

// Notifications
tray.ShowNotification(title, message string)  // OS-level notification
tray.SetAppName(name string)       // Linux: app_name sent with notifications
tray.SetAppIcon(icon string)       // Linux: icon theme name or file path (app_icon)

// Position (Windows only; macOS/Linux return zeros)
x, y, w, h := tray.Bounds()       // Tray icon screen position
```

All setter methods return `*SystemTray` for fluent chaining:
```go
tray.SetIcon(icon).SetTooltip("Ready").SetMenu(menu).Show()
```

### Menu

```go
menu := systray.NewMenu()

item := menu.Add("Label", onClick)                   // Normal item → *MenuItem
check := menu.AddCheckbox("Toggle", checked, onChange) // Checkbox → *MenuItem
radio := menu.AddRadio("mode", "Dark", onSelect)       // Radio item in group "mode" → *MenuItem
menu.AddSeparator()                                    // Separator → *Menu (chaining)
sub := menu.AddSubmenu("More", submenu)                // Submenu → *MenuItem
icon := menu.AddWithIcon("Save", iconPNG, onClick)     // With icon → *MenuItem
```

`Add`, `AddCheckbox`, `AddRadio`, `AddSubmenu`, `AddWithIcon` return `*MenuItem` for dynamic updates. `AddSeparator` returns `*Menu` for chaining. Clicking a checkbox item toggles its checked state before the click handler runs, including a checkbox with no handler.

### Dynamic Menu Updates

Update menu items at runtime from any goroutine — thread-safe, changes are applied in-place via native platform APIs (no menu rebuild). On macOS, tray and menu updates are automatically dispatched to the main thread. All exported methods on `SystemTray`, `Menu` and `MenuItem` are safe for concurrent use; callbacks run synchronously on the platform UI thread and must not block it:

```go
item.SetLabel("New Label")     // Change display text
check.SetChecked(false)        // Change checked state
sub.SetDisabled(true)          // Disable/enable
icon.SetIcon(newIconPNG)       // Change icon
item.SetOnClick(newHandler)    // Replace the click handler
item.InvokeClick()             // Run the click path (checkbox/radio selection, then the handler)

// Thread-safe getters
if check.IsChecked() { ... }   // Read current state
if sub.IsDisabled() { ... }
```

### Menu Lifecycle Hooks

`OnMenuOpen` runs before the top-level context menu is shown, so the hook can update existing items in place before the user sees them. `OnMenuClose` runs after it closes. Submenus and trays with no attached menu do not trigger the hooks; passing `nil` clears one.

```go
tray.OnMenuOpen(func() {
    status.SetLabel("Last checked: " + time.Now().Format("15:04"))
}).OnMenuClose(func() {
    fmt.Println("menu closed")
})
```

Both run synchronously on the platform UI thread and must not block it. Hooks may call `SetLabel`, `SetChecked`, `SetDisabled`, `SetIcon` and `SetOnClick`; they must not call `SetMenu`, `Remove` or `Run`. On Windows and macOS `OnMenuClose` runs before the clicked item's handler; on Linux it is driven by the desktop environment's root `Event(0, "closed")` notification, which some minimal panels do not emit.

### Multiple Trays

```go
// Each tray is independent with its own icon, menu, and handlers
mainTray, err := systray.New(&systray.Options{ID: "my-app-main"})
if err != nil {
    return err
}
mainTray.SetIcon(appIcon).SetMenu(mainMenu).Show()

statusTray, err := systray.New(&systray.Options{ID: "my-app-status"})
if err != nil {
    mainTray.Remove()
    return err
}
statusTray.SetIcon(statusIcon).SetTooltip("Status: OK").Show()
```

## Dark Mode

systray supports automatic icon switching based on the system theme.

**Windows** — Use `SetDarkModeIcon()` to provide an alternative icon for dark mode. The library detects theme changes via `WM_SETTINGCHANGE` with `"ImmersiveColorSet"` and switches icons automatically:

```go
tray.SetIcon(lightIcon).SetDarkModeIcon(darkIcon)
```

**macOS** — Use `SetTemplateIcon()` with a monochrome PNG. macOS renders template images with the correct color for the current menu bar appearance (light or dark). Only the alpha channel matters:

```go
tray.SetTemplateIcon(monochromeIcon)
```

For icons that cannot be monochrome (e.g. a colored status indicator), use `SetDarkModeIcon()` as on Windows. The library observes the status item's effective appearance and switches icons when the menu bar changes between light and dark. Since macOS 11 the menu bar is translucent, so its appearance depends on the desktop picture as well as the system Light/Dark setting; the switch follows the menu bar, not just the system setting:

```go
tray.SetIcon(iconForLightMenuBar).SetDarkModeIcon(iconForDarkMenuBar)
```

**Linux** — The SNI protocol delivers the icon pixmap to the desktop environment, which handles theme adaptation. No special API is needed.

## Notifications

`ShowNotification` sends an OS-level notification from the tray icon:

```go
tray.ShowNotification("Update Available", "Version 2.0 is ready to install.")
```

| Platform | Mechanism | Notes |
|:---------|:----------|:------|
| **Windows** | Balloon tip (`Shell_NotifyIconW` + `NIF_INFO`) | Appears near the tray icon |
| **macOS** | `NSUserNotification` / Notification Center | Requires notification permission on macOS 13+ |
| **Linux** | `org.freedesktop.Notifications` D-Bus | Works on GNOME, KDE, XFCE, and other FreeDesktop-compliant DEs |

On Linux, `SetAppName()` and `SetAppIcon()` set the application name and the icon shown in notifications — the freedesktop `app_name` and `app_icon` parameters. The icon may be an icon theme name or a file path; both default to empty (no icon).

## Icon Guidelines

| Platform | Recommended Size | Format | Notes |
|:---------|:----------------|:-------|:------|
| **Windows** | 16x16, 32x32 | PNG | Provide both sizes for standard and HiDPI |
| **macOS** | 22x22, 44x44 (@2x) | PNG | Monochrome (template), or a light/dark pair via `SetDarkModeIcon()` |
| **Linux** | 22x22, 24x24 | PNG | SNI spec recommends 22x22 |

**Input format:** PNG bytes (`[]byte`). The library handles conversion to native format (HICON, NSImage, ARGB pixmap) internally.

For macOS, use `SetTemplateIcon()` with a **monochrome** PNG (only alpha channel matters). The system automatically adjusts the icon color for light/dark menu bar. For colored icons, provide a light/dark pair with `SetIcon()` and `SetDarkModeIcon()`.

## Architecture

```
systray.New(opts)  ->  SystemTray (public API)
                       |
                  PlatformTray (internal interface)
                       |
          +------------+------------+
          |            |            |
     Win32 impl   macOS impl   Linux impl
     Shell_Notify  NSStatusBar   D-Bus SNI
     IconW         NSStatusItem  StatusNotifierItem
```

Follows the Qt6 `QPlatformSystemTrayIcon` three-layer pattern. Each platform implementation is isolated in its own file with build constraints.

## Usage with gogpu

While systray is fully standalone, it integrates with the [gogpu](https://github.com/gogpu/gogpu) application framework. systray runs its own message loop via `Run()`, or you can manage the lifecycle manually alongside gogpu's event loop:

```go
import (
    "github.com/gogpu/systray"
)

// Create tray icon alongside your gogpu app
tray, err := systray.New(nil)
if err != nil {
    return err
}
tray.SetIcon(icon).SetMenu(menu).Show()

// Show/hide window on tray click
tray.OnClick(func() {
    fmt.Println("Tray clicked — toggle window")
})
```

## Comparison with Alternatives

| Feature | gogpu/systray | getlantern/systray | fyne-io/systray |
|:--------|:------------:|:------------------:|:---------------:|
| Pure Go (zero CGO) | **Yes** | No (CGO on macOS/Linux) | No (CGO on macOS/Linux) |
| Multiple trays | **Yes** | No (single global) | No (single global) |
| Dynamic menu updates | **Yes** (SetLabel/SetChecked/SetDisabled) | Yes (SetTitle/Check/Uncheck) | Yes (SetTitle/Check/Uncheck) |
| Dark mode auto-switch | **Yes** (Windows, macOS) | No | No |
| Template icons (macOS) | **Yes** | Yes | Yes |
| Nested menus | **Yes** | Yes | Yes |
| Menu item icons | **Yes** | Yes | Yes |
| Notifications | **Yes** | No | No |
| Builder pattern | **Yes** | No | No |
| Built-in message loop | **Yes** | Yes | Yes |
| Wayland support | **Yes** (D-Bus SNI) | Yes (D-Bus SNI) | Yes (D-Bus SNI) |

## Contributing

We welcome contributions! See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines.

## Part of the GoGPU Ecosystem

systray is part of the [GoGPU](https://github.com/gogpu) ecosystem — 1.2M+ lines of Pure Go, zero CGO. A GPU computing platform with a WebGPU implementation, shader compiler, 2D graphics library, and GUI toolkit.

| Library | Purpose |
|:--------|:--------|
| [gogpu](https://github.com/gogpu/gogpu) | Application framework, windowing |
| [wgpu](https://github.com/gogpu/wgpu) | Pure Go WebGPU (Vulkan/Metal/DX12/GLES) |
| [naga](https://github.com/gogpu/naga) | Shader compiler (WGSL to SPIR-V/MSL/GLSL/HLSL/DXIL) |
| [gg](https://github.com/gogpu/gg) | 2D graphics with GPU acceleration |
| [ui](https://github.com/gogpu/ui) | GUI toolkit (27 widgets, 4 themes) |
| **[systray](https://github.com/gogpu/systray)** | **System tray (this library)** |

## Star History

<a href="https://starhistory.io">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.starhistory.io/png?repos=gogpu/systray&style=dark" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.starhistory.io/png?repos=gogpu/systray&style=professional" />
   <img alt="Star History Chart" src="https://api.starhistory.io/png?repos=gogpu/systray" width="800" />
 </picture>
</a>

## License

MIT License — see [LICENSE](LICENSE) for details.
