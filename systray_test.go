package systray

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gogpu/systray/internal"
)

// newTestTray creates a SystemTray backed by a mock platform for testing.
// This avoids calling New() which requires actual OS resources.
func newTestTray(t *testing.T) (*SystemTray, *testPlatform) {
	t.Helper()

	mock := &testPlatform{}
	impl := &internal.Tray{
		ID:       internal.NewTrayID(),
		Platform: mock,
	}
	tray := &SystemTray{impl: impl}
	return tray, mock
}

// testPlatform implements internal.PlatformTray and internal.MenuItemUpdater for testing.
type testPlatform struct {
	created            bool
	createErr          error
	externalID         string
	externalIDAtCreate string
	itemIsMenu         bool
	itemIsMenuAtCreate bool
	callbacks          *internal.Callbacks
	icon               []byte
	tooltip            string
	menu               *internal.Menu
	visible            bool
	destroyed          bool
	notifTitle         string
	notifMsg           string
	lastUpdatedItem    *internal.MenuItem
}

func (m *testPlatform) SetExternalID(id string)    { m.externalID = id }
func (m *testPlatform) SetItemIsMenu(isMenu bool) { m.itemIsMenu = isMenu }
func (m *testPlatform) Create() error {
	m.created = true
	m.externalIDAtCreate = m.externalID
	m.itemIsMenuAtCreate = m.itemIsMenu
	return m.createErr
}
func (m *testPlatform) SetIcon(png []byte) error          { m.icon = png; return nil }
func (m *testPlatform) SetTooltip(text string) error      { m.tooltip = text; return nil }
func (m *testPlatform) SetMenu(menu *internal.Menu) error { m.menu = menu; return nil }
func (m *testPlatform) ShowNotification(title, message string) error {
	m.notifTitle = title
	m.notifMsg = message
	return nil
}
func (m *testPlatform) Show() error                  { m.visible = true; return nil }
func (m *testPlatform) Hide() error                  { m.visible = false; return nil }
func (m *testPlatform) Bounds() (int, int, int, int) { return 10, 20, 24, 24 }
func (m *testPlatform) Run() error                   { return nil }
func (m *testPlatform) Destroy()                     { m.destroyed = true }
func (m *testPlatform) UpdateItem(item *internal.MenuItem) error {
	m.lastUpdatedItem = item
	return nil
}

// --- ID tests ---

func TestSystemTray_ID_NonZero(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)
	if tray.ID() == 0 {
		t.Error("ID() returned zero, which is invalid")
	}
}

func TestSystemTray_ID_Unique(t *testing.T) {
	t.Parallel()

	tray1, _ := newTestTray(t)
	tray2, _ := newTestTray(t)

	if tray1.ID() == tray2.ID() {
		t.Errorf("two trays have same ID: %d", tray1.ID())
	}
}

func TestSystemTray_ID_MultipleUnique(t *testing.T) {
	t.Parallel()

	const count = 20
	seen := make(map[TrayID]bool, count)

	for i := 0; i < count; i++ {
		tray, _ := newTestTray(t)
		id := tray.ID()
		if id == 0 {
			t.Fatalf("ID() returned zero on iteration %d", i)
		}
		if seen[id] {
			t.Fatalf("duplicate ID %d on iteration %d", id, i)
		}
		seen[id] = true
	}
}

// --- SetIcon tests ---

func TestSystemTray_SetIcon(t *testing.T) {
	t.Parallel()

	tray, mock := newTestTray(t)
	icon := []byte{0x89, 0x50, 0x4E, 0x47}

	result := tray.SetIcon(icon)

	if result != tray {
		t.Error("SetIcon should return the same *SystemTray for chaining")
	}
	if len(mock.icon) != 4 {
		t.Errorf("platform received icon length = %d, want 4", len(mock.icon))
	}
}

// --- SetDarkModeIcon tests ---

func TestSystemTray_SetDarkModeIcon(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)
	dark := []byte{0xDE, 0xAD}

	result := tray.SetDarkModeIcon(dark)

	if result != tray {
		t.Error("SetDarkModeIcon should return the same *SystemTray for chaining")
	}
	if len(tray.impl.DarkModeIcon) != 2 {
		t.Errorf("dark mode icon length = %d, want 2", len(tray.impl.DarkModeIcon))
	}
}

// --- SetTemplateIcon tests ---

func TestSystemTray_SetTemplateIcon(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)
	tmpl := []byte{0xCA, 0xFE}

	result := tray.SetTemplateIcon(tmpl)

	if result != tray {
		t.Error("SetTemplateIcon should return the same *SystemTray for chaining")
	}
	if len(tray.impl.TemplateIcon) != 2 {
		t.Errorf("template icon length = %d, want 2", len(tray.impl.TemplateIcon))
	}
}

// --- SetTooltip tests ---

func TestSystemTray_SetTooltip(t *testing.T) {
	t.Parallel()

	tray, mock := newTestTray(t)

	result := tray.SetTooltip("GoGPU App")

	if result != tray {
		t.Error("SetTooltip should return the same *SystemTray for chaining")
	}
	if mock.tooltip != "GoGPU App" {
		t.Errorf("platform tooltip = %q, want %q", mock.tooltip, "GoGPU App")
	}
}

// --- SetMenu tests ---

func TestSystemTray_SetMenu(t *testing.T) {
	t.Parallel()

	tray, mock := newTestTray(t)
	menu := NewMenu()
	menu.Add("Open", nil)
	menu.AddSeparator()
	menu.Add("Quit", nil)

	result := tray.SetMenu(menu)

	if result != tray {
		t.Error("SetMenu should return the same *SystemTray for chaining")
	}
	if mock.menu == nil {
		t.Fatal("platform menu is nil")
	}
	if len(mock.menu.Items) != 3 {
		t.Errorf("platform menu has %d items, want 3", len(mock.menu.Items))
	}
}

func TestSystemTray_SetMenuNilRemovesMenu(t *testing.T) {
	t.Parallel()

	tray, mock := newTestTray(t)
	tray.SetMenu(NewMenu())

	result := tray.SetMenu(nil)

	if result != tray {
		t.Error("SetMenu should return the same *SystemTray for chaining")
	}
	if tray.impl.Menu != nil {
		t.Error("tray menu should be nil after SetMenu(nil)")
	}
	if mock.menu != nil {
		t.Error("platform menu should be nil after SetMenu(nil)")
	}
}

// --- OnClick / OnDoubleClick / OnRightClick tests ---

func TestSystemTray_OnClick(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)

	called := false
	result := tray.OnClick(func() { called = true })

	if result != tray {
		t.Error("OnClick should return the same *SystemTray for chaining")
	}
	if tray.impl.Callbacks.OnClick == nil {
		t.Fatal("OnClick callback is nil")
	}

	tray.impl.Callbacks.OnClick()
	if !called {
		t.Error("OnClick callback was not invoked")
	}
}

func TestSystemTray_OnDoubleClick(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)

	called := false
	result := tray.OnDoubleClick(func() { called = true })

	if result != tray {
		t.Error("OnDoubleClick should return the same *SystemTray for chaining")
	}
	if tray.impl.Callbacks.OnDoubleClick == nil {
		t.Fatal("OnDoubleClick callback is nil")
	}

	tray.impl.Callbacks.OnDoubleClick()
	if !called {
		t.Error("OnDoubleClick callback was not invoked")
	}
}

func TestSystemTray_OnRightClick(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)

	called := false
	result := tray.OnRightClick(func() { called = true })

	if result != tray {
		t.Error("OnRightClick should return the same *SystemTray for chaining")
	}
	if tray.impl.Callbacks.OnRightClick == nil {
		t.Fatal("OnRightClick callback is nil")
	}

	tray.impl.Callbacks.OnRightClick()
	if !called {
		t.Error("OnRightClick callback was not invoked")
	}
}

// --- ShowNotification tests ---

func TestSystemTray_ShowNotification(t *testing.T) {
	t.Parallel()

	tray, mock := newTestTray(t)

	result := tray.ShowNotification("Update", "Version 2.0 available")

	if result != tray {
		t.Error("ShowNotification should return the same *SystemTray for chaining")
	}
	if mock.notifTitle != "Update" {
		t.Errorf("notification title = %q, want %q", mock.notifTitle, "Update")
	}
	if mock.notifMsg != "Version 2.0 available" {
		t.Errorf("notification message = %q, want %q", mock.notifMsg, "Version 2.0 available")
	}
}

// --- Show / Hide tests ---

func TestSystemTray_Show(t *testing.T) {
	t.Parallel()

	tray, mock := newTestTray(t)

	result := tray.Show()

	if result != tray {
		t.Error("Show should return the same *SystemTray for chaining")
	}
	if !mock.visible {
		t.Error("platform should be visible after Show()")
	}
}

func TestSystemTray_Hide(t *testing.T) {
	t.Parallel()

	tray, mock := newTestTray(t)

	_ = tray.Show()
	result := tray.Hide()

	if result != tray {
		t.Error("Hide should return the same *SystemTray for chaining")
	}
	if mock.visible {
		t.Error("platform should not be visible after Hide()")
	}
}

// --- Bounds tests ---

func TestSystemTray_Bounds(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)

	x, y, w, h := tray.Bounds()
	if x != 10 || y != 20 || w != 24 || h != 24 {
		t.Errorf("Bounds() = (%d, %d, %d, %d), want (10, 20, 24, 24)", x, y, w, h)
	}
}

// --- Run tests ---

func TestSystemTray_Run(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)

	err := tray.Run()
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

// --- Remove tests ---

func TestSystemTray_Remove(t *testing.T) {
	t.Parallel()

	tray, mock := newTestTray(t)

	_ = tray.Show()
	tray.Remove()

	if !mock.destroyed {
		t.Error("platform.Destroy should have been called")
	}
}

// --- Builder pattern chaining tests ---

func TestSystemTray_BuilderChaining(t *testing.T) {
	t.Parallel()

	tray, mock := newTestTray(t)
	menu := NewMenu()
	menu.Add("Quit", nil)

	// Full builder chain.
	result := tray.
		SetIcon([]byte{0x01}).
		SetDarkModeIcon([]byte{0x02}).
		SetTemplateIcon([]byte{0x03}).
		SetTooltip("Builder Test").
		SetMenu(menu).
		OnClick(func() {}).
		OnDoubleClick(func() {}).
		OnRightClick(func() {}).
		ShowNotification("Title", "Body").
		Show()

	if result != tray {
		t.Error("full builder chain should return the same *SystemTray")
	}
	if len(mock.icon) != 1 {
		t.Errorf("icon not set via builder chain")
	}
	if mock.tooltip != "Builder Test" {
		t.Errorf("tooltip not set via builder chain: %q", mock.tooltip)
	}
	if mock.menu == nil {
		t.Error("menu not set via builder chain")
	}
	if !mock.visible {
		t.Error("not visible after builder chain")
	}
	if mock.notifTitle != "Title" {
		t.Errorf("notification not sent via builder chain")
	}
}

func TestSystemTray_BuilderChaining_MinimalQuickStart(t *testing.T) {
	t.Parallel()

	// Replicate the quick start from doc.go:
	//   tray, err := systray.New(nil)
	//   tray.SetIcon(iconPNG).SetTooltip("My App").SetMenu(menu).Show()
	tray, mock := newTestTray(t)
	menu := NewMenu()
	menu.Add("Quit", nil)

	tray.SetIcon([]byte{0xFF}).SetTooltip("My App").SetMenu(menu).Show()

	if !mock.visible {
		t.Error("quick start builder pattern did not make tray visible")
	}
}

// --- Callback pointer sharing test ---

func TestSystemTray_CallbackPointerSharing(t *testing.T) {
	t.Parallel()

	// Verify that callbacks set via OnClick/OnDoubleClick/OnRightClick on
	// the public SystemTray are visible through impl.Callbacks. This is the
	// core of the pointer sharing design: platform code holds a pointer to
	// impl.Callbacks and sees updates made after creation.
	tray, _ := newTestTray(t)

	clickCalled := false
	dblClickCalled := false
	rightClickCalled := false

	tray.OnClick(func() { clickCalled = true })
	tray.OnDoubleClick(func() { dblClickCalled = true })
	tray.OnRightClick(func() { rightClickCalled = true })

	// Platform would call these via the Callbacks pointer.
	tray.impl.Callbacks.OnClick()
	tray.impl.Callbacks.OnDoubleClick()
	tray.impl.Callbacks.OnRightClick()

	if !clickCalled {
		t.Error("OnClick not callable through impl.Callbacks")
	}
	if !dblClickCalled {
		t.Error("OnDoubleClick not callable through impl.Callbacks")
	}
	if !rightClickCalled {
		t.Error("OnRightClick not callable through impl.Callbacks")
	}
}

// --- MenuItem dynamic update tests ---

func TestMenuItem_SetLabel(t *testing.T) {
	t.Parallel()
	tray, mock := newTestTray(t)
	menu := NewMenu()
	item := menu.Add("Original", nil)
	tray.SetMenu(menu)

	item.SetLabel("Updated")

	if item.impl.Label != "Updated" {
		t.Errorf("label = %q, want %q", item.impl.Label, "Updated")
	}
	if mock.lastUpdatedItem == nil {
		t.Error("UpdateItem was not called on platform")
	}
}

func TestMenuItem_SetChecked(t *testing.T) {
	t.Parallel()
	tray, _ := newTestTray(t)
	menu := NewMenu()
	item := menu.AddCheckbox("Toggle", false, nil)
	tray.SetMenu(menu)

	item.SetChecked(true)

	if !item.impl.Checked {
		t.Error("checked should be true")
	}
}

func TestMenuItem_SetDisabled(t *testing.T) {
	t.Parallel()
	tray, _ := newTestTray(t)
	menu := NewMenu()
	item := menu.Add("Action", nil)
	tray.SetMenu(menu)

	item.SetDisabled(true)

	if !item.impl.Disabled {
		t.Error("disabled should be true")
	}
}

func TestMenuItem_SetLabel_BeforeSetMenu(t *testing.T) {
	t.Parallel()
	menu := NewMenu()
	item := menu.Add("Original", nil)

	// Update before SetMenu — should work without panic, just no platform dispatch.
	item.SetLabel("Updated")

	if item.impl.Label != "Updated" {
		t.Errorf("label = %q, want %q", item.impl.Label, "Updated")
	}
}

func TestMenuItem_ID_Unique(t *testing.T) {
	t.Parallel()
	menu := NewMenu()
	item1 := menu.Add("One", nil)
	item2 := menu.Add("Two", nil)

	if item1.impl.ID() == item2.impl.ID() {
		t.Error("menu items should have unique IDs")
	}
}

// --- New / Options tests ---

func stubNewPlatformTray(t *testing.T, mock *testPlatform) {
	t.Helper()
	orig := newPlatformTray
	newPlatformTray = func(callbacks *internal.Callbacks) internal.PlatformTray {
		mock.callbacks = callbacks
		return mock
	}
	t.Cleanup(func() {
		newPlatformTray = orig
	})
}

func stubExecutablePath(t *testing.T, path string, err error) {
	t.Helper()
	orig := executablePath
	executablePath = func() (string, error) {
		return path, err
	}
	t.Cleanup(func() {
		executablePath = orig
	})
}

func TestNew_NilOptionsUsesExecutableDefaultID(t *testing.T) {
	mock := &testPlatform{}
	stubNewPlatformTray(t, mock)
	stubExecutablePath(t, filepath.Join("usr", "local", "bin", "demo-app.exe"), nil)

	tray, err := New(nil)
	if err != nil {
		t.Fatalf("New(nil) returned unexpected error: %v", err)
	}
	if tray == nil || tray.ID() == 0 {
		t.Fatal("New(nil) returned invalid tray")
	}
	if !mock.created {
		t.Error("platform.Create was not called")
	}
	if mock.destroyed {
		t.Error("platform.Destroy should not be called on success")
	}
	if mock.externalIDAtCreate != "demo-app" {
		t.Errorf("external ID at Create = %q, want %q", mock.externalIDAtCreate, "demo-app")
	}
}

func TestNew_ExplicitIDAppliedBeforeCreate(t *testing.T) {
	mock := &testPlatform{}
	stubNewPlatformTray(t, mock)

	tray, err := New(&Options{ID: "com.example.demo", ItemIsMenu: true})
	if err != nil {
		t.Fatalf("New returned unexpected error: %v", err)
	}
	if mock.externalIDAtCreate != "com.example.demo" {
		t.Errorf("external ID at Create = %q, want %q", mock.externalIDAtCreate, "com.example.demo")
	}
	if !mock.itemIsMenuAtCreate {
		t.Error("itemIsMenu at Create = false, want true")
	}

	// Fluent setters must update the shared Callbacks pointer held by platform.
	updated := false
	tray.OnClick(func() { updated = true })
	mock.callbacks.OnClick()
	if !updated {
		t.Error("platform did not observe OnClick update through shared Callbacks pointer")
	}

	var opened, closed bool
	tray.OnMenuOpen(func() { opened = true }).OnMenuClose(func() { closed = true })
	mock.callbacks.InvokeMenuOpen()
	mock.callbacks.InvokeMenuClose()
	if !opened || !closed {
		t.Errorf("platform menu lifecycle hooks via shared pointer: opened=%v closed=%v, want both true", opened, closed)
	}
}

func TestSystemTray_OnMenuOpenClose(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)

	// Default nil hooks are no-ops.
	tray.impl.Callbacks.InvokeMenuOpen()
	tray.impl.Callbacks.InvokeMenuClose()

	var events []string
	if got := tray.OnMenuOpen(func() { events = append(events, "open") }); got != tray {
		t.Error("OnMenuOpen should return the same *SystemTray for chaining")
	}
	if got := tray.OnMenuClose(func() { events = append(events, "close") }); got != tray {
		t.Error("OnMenuClose should return the same *SystemTray for chaining")
	}

	tray.impl.Callbacks.InvokeMenuOpen()
	tray.impl.Callbacks.InvokeMenuClose()
	if len(events) != 2 || events[0] != "open" || events[1] != "close" {
		t.Fatalf("events = %v, want [open close]", events)
	}

	// Clearing with nil stops invocation.
	tray.OnMenuOpen(nil).OnMenuClose(nil)
	tray.impl.Callbacks.InvokeMenuOpen()
	tray.impl.Callbacks.InvokeMenuClose()
	if len(events) != 2 {
		t.Fatalf("events after nil clear = %v, want no new calls", events)
	}
}

func TestSystemTray_OnMenuOpenClose_ReplacesItselfWithoutDeadlock(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)

	var calls int
	tray.OnMenuOpen(func() {
		calls++
		tray.OnMenuOpen(func() { calls += 10 })
	})
	tray.OnMenuClose(func() {
		calls += 100
		tray.OnMenuClose(nil)
	})

	tray.impl.Callbacks.InvokeMenuOpen()
	tray.impl.Callbacks.InvokeMenuOpen()
	tray.impl.Callbacks.InvokeMenuClose()
	tray.impl.Callbacks.InvokeMenuClose()

	if calls != 111 {
		t.Errorf("calls = %d, want 111", calls)
	}
}

func TestSystemTray_OnMenuOpenClose_Concurrent(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)

	var openCalls, closeCalls atomic.Int64
	var wg sync.WaitGroup

	for g := 0; g < 4; g++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if i%3 == 0 {
					tray.OnMenuOpen(nil)
					tray.OnMenuClose(nil)
				} else {
					tray.OnMenuOpen(func() { openCalls.Add(1) })
					tray.OnMenuClose(func() { closeCalls.Add(1) })
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				tray.impl.Callbacks.InvokeMenuOpen()
				tray.impl.Callbacks.InvokeMenuClose()
			}
		}()
	}

	wg.Wait()
	// Reaching here under -race without a data race is the primary assertion;
	// also verify the final state accepts a fresh callback cleanly.
	var finalOpen, finalClose atomic.Bool
	tray.OnMenuOpen(func() { finalOpen.Store(true) })
	tray.OnMenuClose(func() { finalClose.Store(true) })
	tray.impl.Callbacks.InvokeMenuOpen()
	tray.impl.Callbacks.InvokeMenuClose()
	if !finalOpen.Load() || !finalClose.Load() {
		t.Errorf("final hooks failed: open=%v close=%v", finalOpen.Load(), finalClose.Load())
	}
}

func TestNew_CreateErrorDestroysAndReturnsError(t *testing.T) {
	wantErr := errors.New("platform init failed")
	mock := &testPlatform{createErr: wantErr}
	stubNewPlatformTray(t, mock)

	tray, err := New(&Options{ID: "failing-app"})
	if !errors.Is(err, wantErr) {
		t.Fatalf("New error = %v, want %v", err, wantErr)
	}
	if tray != nil {
		t.Errorf("New returned non-nil tray on error: %v", tray)
	}
	if !mock.destroyed {
		t.Error("platform.Destroy should be called when Create fails")
	}
}

func TestNew_ExecutableErrorFallsBackToDefaultID(t *testing.T) {
	mock := &testPlatform{}
	stubNewPlatformTray(t, mock)
	stubExecutablePath(t, "", errors.New("executable unavailable"))

	if _, err := New(&Options{}); err != nil {
		t.Fatalf("New returned unexpected error: %v", err)
	}
	if mock.externalIDAtCreate != defaultTrayID {
		t.Errorf("external ID at Create = %q, want %q", mock.externalIDAtCreate, defaultTrayID)
	}
}

func TestTrayIDFromExecutable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		exe  string
		want string
	}{
		{name: "empty", exe: "", want: defaultTrayID},
		{name: "dot", exe: ".", want: defaultTrayID},
		{name: "root separator", exe: string(filepath.Separator), want: defaultTrayID},
		{name: "dotfile only", exe: filepath.Join("dir", ".hidden"), want: defaultTrayID},
		{name: "plain binary", exe: filepath.Join("usr", "bin", "my-app"), want: "my-app"},
		{name: "binary with exe extension", exe: filepath.Join("app", "MyApp.exe"), want: "MyApp"},
		{name: "binary with multiple dots", exe: filepath.Join("app", "my.app.bin"), want: "my.app"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := trayIDFromExecutable(tc.exe); got != tc.want {
				t.Errorf("trayIDFromExecutable(%q) = %q, want %q", tc.exe, got, tc.want)
			}
		})
	}
}

func TestSystemTray_SetAppIcon(t *testing.T) {
	t.Parallel()

	tray, _ := newTestTray(t)
	if got := tray.SetAppIcon("com.example.app"); got != tray {
		t.Error("SetAppIcon should return the tray for chaining")
	}
	if tray.impl.AppIcon != "com.example.app" {
		t.Errorf("AppIcon = %q, want com.example.app", tray.impl.AppIcon)
	}
}
