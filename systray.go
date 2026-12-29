package systray

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/gogpu/systray/internal"
)

const defaultTrayID = "systray"

var (
	newPlatformTray = internal.NewPlatformTray
	executablePath  = os.Executable
)

// TrayID uniquely identifies a system tray icon. Zero is invalid.
type TrayID uint32

// Options configures a SystemTray created by New.
// Passing nil to New uses the zero-value Options.
type Options struct {
	// ID sets a stable application or tray identifier before platform creation.
	//
	// On Linux, ID is exported as the constant StatusNotifierItem "Id" D-Bus
	// property so desktop panels can remember icon visibility across restarts.
	// On Windows, ID is hashed to derive a deterministic NOTIFYICONDATA.uID
	// instead of a per-process sequential counter.
	// On macOS, NSStatusBar has no equivalent identifier and ID is ignored.
	//
	// When ID is empty (or opts is nil), New derives a default from the current
	// executable's base name without its file extension, falling back to
	// "systray" if the executable path cannot be determined.
	ID string

	// ItemIsMenu configures whether left-clicking the tray icon opens the
	// context menu instead of triggering OnClick (Activate).
	//
	// On Linux, this is exported as the constant StatusNotifierItem "ItemIsMenu"
	// D-Bus property. When false (the default), left-click invokes OnClick and
	// right-click opens the menu; when true, left-click opens the menu directly.
	// On Windows and macOS, this option is ignored.
	ItemIsMenu bool
}

// SystemTray represents a system tray icon with context menu.
// Create with New. All setter methods return *SystemTray for chaining.
type SystemTray struct {
	impl *internal.Tray
}

// New creates and initializes a new system tray icon.
// Pass nil for default options.
//
// If platform initialization fails, New releases any partially allocated
// resources and returns the error.
func New(opts *Options) (*SystemTray, error) {
	var cfg Options
	if opts != nil {
		cfg = *opts
	}

	t := &SystemTray{
		impl: &internal.Tray{
			ID: internal.NewTrayID(),
		},
	}
	// Pass pointer to impl.Callbacks so platform sees updates from fluent callback setters.
	platform := newPlatformTray(&t.impl.Callbacks)
	if setter, ok := platform.(interface{ SetExternalID(string) }); ok {
		setter.SetExternalID(resolveTrayID(cfg.ID))
	}
	if setter, ok := platform.(interface{ SetItemIsMenu(bool) }); ok {
		setter.SetItemIsMenu(cfg.ItemIsMenu)
	}
	t.impl.Platform = platform
	if err := platform.Create(); err != nil {
		platform.Destroy()
		return nil, err
	}
	return t, nil
}

func resolveTrayID(id string) string {
	if id != "" {
		return id
	}
	exe, err := executablePath()
	if err != nil {
		return defaultTrayID
	}
	return trayIDFromExecutable(exe)
}

func trayIDFromExecutable(exe string) string {
	base := filepath.Base(exe)
	if base == "." || base == string(filepath.Separator) {
		return defaultTrayID
	}
	name := strings.TrimSuffix(base, filepath.Ext(base))
	if name == "" {
		return defaultTrayID
	}
	return name
}

// ID returns the unique identifier for this tray icon.
func (t *SystemTray) ID() TrayID {
	return TrayID(t.impl.ID)
}

// SetIcon sets the tray icon from PNG bytes.
func (t *SystemTray) SetIcon(png []byte) *SystemTray {
	_ = t.impl.SetIcon(png)
	return t
}

// SetDarkModeIcon sets an alternative icon for dark mode (Windows, macOS).
// When set, the tray automatically switches between the light and dark icons
// based on the system theme. On Windows, theme changes are detected via
// WM_SETTINGCHANGE with "ImmersiveColorSet". On macOS, the icon follows the
// menu bar's effective appearance, which also depends on the desktop picture
// behind the translucent menu bar; it is ignored while a template icon is set.
func (t *SystemTray) SetDarkModeIcon(png []byte) *SystemTray {
	_ = t.impl.SetDarkModeIcon(png)
	return t
}

// SetTemplateIcon sets a macOS template image (monochrome, adapts to theme).
func (t *SystemTray) SetTemplateIcon(png []byte) *SystemTray {
	t.impl.SetTemplateIcon(png)
	return t
}

// SetAppName sets the application name used in notifications on Linux.
// On Windows and macOS, the OS determines the application identity automatically.
func (t *SystemTray) SetAppName(name string) *SystemTray {
	t.impl.SetAppName(name)
	return t
}

// SetAppIcon sets the icon shown in notifications on Linux: an icon theme name
// or a file path, passed to the notification server as app_icon. An empty
// string shows no icon (the default). On Windows and macOS, notifications show
// the application icon.
func (t *SystemTray) SetAppIcon(icon string) *SystemTray {
	t.impl.SetAppIcon(icon)
	return t
}

// SetTooltip sets the hover tooltip text.
func (t *SystemTray) SetTooltip(text string) *SystemTray {
	_ = t.impl.SetTooltip(text)
	return t
}

// SetMenu attaches a context menu to the tray icon. Pass nil to remove the
// current menu.
func (t *SystemTray) SetMenu(menu *Menu) *SystemTray {
	var internalMenu *internal.Menu
	if menu != nil {
		internalMenu = menu.impl
	}
	_ = t.impl.SetMenu(internalMenu)
	return t
}

// OnClick registers a left-click handler.
func (t *SystemTray) OnClick(fn func()) *SystemTray {
	t.impl.Callbacks.OnClick = fn
	return t
}

// OnDoubleClick registers a double-click handler.
func (t *SystemTray) OnDoubleClick(fn func()) *SystemTray {
	t.impl.Callbacks.OnDoubleClick = fn
	return t
}

// OnRightClick registers a right-click handler.
func (t *SystemTray) OnRightClick(fn func()) *SystemTray {
	t.impl.Callbacks.OnRightClick = fn
	return t
}

// OnMenuOpen registers a callback invoked when the top-level context menu is
// about to open. Pass nil to clear the handler. Submenus and trays with no
// attached menu do not trigger this hook.
//
// Safe for concurrent use from any goroutine; an open event already being
// dispatched on the platform UI thread may still invoke the previous handler.
//
// Execution contract:
//   - Runs synchronously on the platform UI / event thread (Windows message
//     loop, macOS main thread, Linux D-Bus service dispatch) and must not block
//     it; offload long-running work to a separate goroutine. On Linux, menu
//     lifecycle and click callbacks are serialized so they never overlap
//     concurrently.
//   - Platform timing: called before the menu is shown on all three platforms —
//     just before TrackPopupMenu on Windows, from NSMenuDelegate menuWillOpen:
//     on macOS, and from com.canonical.dbusmenu AboutToShow(0) (and
//     AboutToShowGroup when 0 is present) on Linux.
//   - Re-entrancy: hooks may update existing menu items in place via
//     MenuItem.SetLabel, SetChecked, SetDisabled, SetIcon, and SetOnClick.
//     Hooks must not call SetMenu, Remove, or Run.
func (t *SystemTray) OnMenuOpen(fn func()) *SystemTray {
	t.impl.Callbacks.SetOnMenuOpen(fn)
	return t
}

// OnMenuClose registers a callback invoked when the top-level context menu
// closes. Pass nil to clear the handler. Submenus and trays with no attached
// menu do not trigger this hook.
//
// Safe for concurrent use from any goroutine; a close event already being
// dispatched on the platform UI thread may still invoke the previous handler.
//
// Execution contract:
//   - Runs synchronously on the platform UI / event thread (Windows message
//     loop, macOS main thread, Linux D-Bus service dispatch) and must not block
//     it; offload long-running work to a separate goroutine. On Linux, menu
//     lifecycle and click callbacks are serialized so they never overlap
//     concurrently.
//   - Platform timing: called after the menu closes and before the selected
//     item's click handler runs on Windows and macOS (matching AppKit's
//     menuDidClose: -> action ordering). On Linux, it is driven by the
//     com.canonical.dbusmenu root Event(0, "closed") (and EventGroup)
//     notification from the desktop environment (some minimal panels may not
//     emit it).
//   - Re-entrancy: hooks may update existing menu items in place via
//     MenuItem.SetLabel, SetChecked, SetDisabled, SetIcon, and SetOnClick.
//     Hooks must not call SetMenu, Remove, or Run.
func (t *SystemTray) OnMenuClose(fn func()) *SystemTray {
	t.impl.Callbacks.SetOnMenuClose(fn)
	return t
}

// ShowNotification displays an OS-level notification.
func (t *SystemTray) ShowNotification(title, message string) *SystemTray {
	_ = t.impl.ShowNotification(title, message)
	return t
}

// Show makes the tray icon visible.
func (t *SystemTray) Show() *SystemTray {
	_ = t.impl.Show()
	return t
}

// Hide makes the tray icon invisible without removing it.
func (t *SystemTray) Hide() *SystemTray {
	_ = t.impl.Hide()
	return t
}

// Run blocks the calling goroutine, pumping the platform message loop.
// Call from main() after Show(). Returns when Quit() is called.
func (t *SystemTray) Run() error {
	return t.impl.Run()
}

// Remove destroys the tray icon and releases all resources.
// After Remove, the tray's setters, Hide, ShowNotification, and the
// setters of its menu items have no effect.
func (t *SystemTray) Remove() {
	t.impl.Remove()
}

// Bounds returns the tray icon's screen position (x, y, width, height).
func (t *SystemTray) Bounds() (x, y, w, h int) {
	return t.impl.Bounds()
}
