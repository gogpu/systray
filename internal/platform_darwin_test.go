//go:build darwin

package internal

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gogpu/systray/internal/darwin"
)

func TestShouldStopDarwinApplication(t *testing.T) {
	tests := []struct {
		name                string
		remainingTrays      int
		wantApplicationStop bool
	}{
		{name: "last tray removed", remainingTrays: 0, wantApplicationStop: true},
		{name: "one tray remains", remainingTrays: 1, wantApplicationStop: false},
		{name: "multiple trays remain", remainingTrays: 2, wantApplicationStop: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := shouldStopDarwinApplication(test.remainingTrays); got != test.wantApplicationStop {
				t.Errorf("shouldStopDarwinApplication(%d) = %v, want %v", test.remainingTrays, got, test.wantApplicationStop)
			}
		})
	}
}

// newTestDarwinTray creates a tray whose click target is registered, without a
// status item: menu trees can be built and clicked without touching NSStatusBar.
func newTestDarwinTray(t *testing.T) *darwinTray {
	t.Helper()

	initDarwinSels()
	initDarwinClasses()

	cls, err := registerGoSystrayTarget()
	if err != nil {
		t.Fatalf("register target class: %v", err)
	}

	target := darwin.ID(cls).Send(darwinSels.alloc)
	target = target.Send(darwinSels.init)
	if target.IsNil() {
		t.Fatal("failed to create GoSystrayTarget")
	}

	tray := NewPlatformTray(nil).(*darwinTray)
	tray.target = target

	trayRegistryMu.Lock()
	trayRegistryMap[target.Ptr()] = tray
	trayRegistryMu.Unlock()

	t.Cleanup(func() {
		trayRegistryMu.Lock()
		delete(trayRegistryMap, target.Ptr())
		trayRegistryMu.Unlock()
	})

	return tray
}

// click delivers an NSMenuItem action the way AppKit does, so the whole
// menuItemClicked: path (tag lookup, owning NSMenu, callback) is exercised.
func click(t *testing.T, tray *darwinTray, sender darwin.ID) {
	t.Helper()
	tray.target.SendPtr(darwin.RegisterSelector("menuItemClicked:"), sender.Ptr())
}

// TestClickAfterPublishResolvesClickedMenu is the macOS regression for the
// reviewed ordering problem: AppKit sends menuDidClose: before the clicked
// item's action, so the rebuild is published first. The click must still reach
// the item of the menu that was on screen, not be dropped by the new build.
func TestClickAfterPublishResolvesClickedMenu(t *testing.T) {
	tray := newTestDarwinTray(t)

	var fired []string
	menuA := NewMenu()
	menuA.Add("Kept", func() { fired = append(fired, "kept") })
	vanishing := menuA.Add("View Logs", func() { fired = append(fired, "view logs") })

	displayed, err := tray.buildMenuTree(menuA)
	if err != nil {
		t.Fatalf("build menu A: %v", err)
	}
	tray.menuMu.Lock()
	tray.adoptBuildLocked(displayed)
	tray.menuOpen = true
	tray.menuMu.Unlock()

	// A rebuild arrives while the menu is on screen; it creates new items, so
	// the displayed item's tag exists only in the old build.
	menuB := NewMenu()
	menuB.Add("Kept", func() { fired = append(fired, "kept again") })
	menuB.Add("Other", func() { fired = append(fired, "other") })
	queued, err := tray.buildMenuTree(menuB)
	if err != nil {
		t.Fatalf("build menu B: %v", err)
	}
	tray.menuMu.Lock()
	tray.pending = queued
	tray.menuMu.Unlock()

	// AppKit order: the menu closes (which publishes the rebuild), then the
	// chosen item's action is delivered.
	tray.menuDidClose(displayed.menu)

	if got := tray.currentMenu(); got.Ptr() != queued.menu.Ptr() {
		t.Fatalf("queued menu not published: %#x", got.Ptr())
	}

	click(t, tray, displayed.items[vanishing.ID()])
	if len(fired) != 1 || fired[0] != "view logs" {
		t.Fatalf("fired %v, want [view logs]", fired)
	}

	// A click on the newly published menu reaches its own callback.
	other := menuB.Items[1]
	click(t, tray, queued.items[other.ID()])
	if len(fired) != 2 || fired[1] != "other" {
		t.Fatalf("fired %v, want [view logs other]", fired)
	}

	// A tag from a build nobody owns resolves to nothing.
	if fn := tray.callbackForMenu(displayed.menu.Ptr(), 0xFFFF); fn != nil {
		t.Error("unknown tag resolved to a callback")
	}
}

// TestClickAfterMissedCloseKeepsDispatching covers a delegate that never sent
// menuDidClose: the queued rebuild is applied on the next menuWillOpen, and
// clicks from the menu that was on screen still dispatch.
func TestClickAfterMissedCloseKeepsDispatching(t *testing.T) {
	tray := newTestDarwinTray(t)

	var fired []string
	menuA := NewMenu()
	stale := menuA.Add("Stale", func() { fired = append(fired, "stale") })

	displayed, err := tray.buildMenuTree(menuA)
	if err != nil {
		t.Fatalf("build menu A: %v", err)
	}
	tray.menuMu.Lock()
	tray.adoptBuildLocked(displayed)
	tray.menuOpen = true
	tray.menuMu.Unlock()

	menuB := NewMenu()
	menuB.Add("Fresh", nil)
	queued, err := tray.buildMenuTree(menuB)
	if err != nil {
		t.Fatalf("build menu B: %v", err)
	}
	tray.menuMu.Lock()
	tray.pending = queued
	tray.menuMu.Unlock()

	// The next open recovers the queued build and leaves the old one
	// dispatchable for the click that is still in flight.
	tray.menuWillOpen()

	if got := tray.currentMenu(); got.Ptr() != queued.menu.Ptr() {
		t.Fatalf("queued menu not recovered: %#x", got.Ptr())
	}
	click(t, tray, displayed.items[stale.ID()])
	if len(fired) != 1 || fired[0] != "stale" {
		t.Fatalf("fired %v, want [stale]", fired)
	}
}

// TestUpdateReachesQueuedMenu covers an update that arrives between a queued
// SetMenu and its publish: the queued NSMenu is not on screen yet, but it is
// the one that will be, so it is updated as well.
func TestUpdateReachesQueuedMenu(t *testing.T) {
	tray := newTestDarwinTray(t)

	menuA := NewMenu()
	menuA.Add("Shown", nil)
	displayed, err := tray.buildMenuTree(menuA)
	if err != nil {
		t.Fatalf("build menu A: %v", err)
	}
	tray.menuMu.Lock()
	tray.adoptBuildLocked(displayed)
	tray.menuOpen = true
	tray.menuMu.Unlock()

	shared := NewMenu().Add("Shared", nil)
	sharedCheckbox := NewMenu().AddCheckbox("Check", true, nil)
	menuB := NewMenu()
	menuB.Items = append(menuB.Items, shared, sharedCheckbox)
	queued, err := tray.buildMenuTree(menuB)
	if err != nil {
		t.Fatalf("build menu B: %v", err)
	}
	tray.menuMu.Lock()
	tray.pending = queued
	tray.menuMu.Unlock()

	if !tray.tracksItem(shared.ID()) {
		t.Fatal("item of the queued menu is not tracked")
	}
	if handles := tray.itemHandles(shared.ID()); len(handles) != 1 || handles[0].Ptr() != queued.items[shared.ID()].Ptr() {
		t.Fatalf("handles = %v, want the queued menu item", handles)
	}

	// Applying the update natively touches the queued NSMenuItem only.
	shared.Label = "Renamed"
	sharedCheckbox.Checked = false
	tray.applyItemUpdate(shared.snapshot())
	tray.applyItemUpdate(sharedCheckbox.snapshot())

	title := queued.items[shared.ID()].Send(darwin.RegisterSelector("title"))
	if title.IsNil() {
		t.Fatal("queued menu item has no title")
	}
	// isEqualToString: returns a BOOL, which SendPtr surfaces as 0 or 1.
	want := darwin.NewNSString("Renamed")
	if title.SendPtr(darwin.RegisterSelector("isEqualToString:"), want.Ptr()).IsNil() {
		t.Error("queued menu item title was not updated")
	}
	// NSControlStateValueOff is 0.
	if state := queued.items[sharedCheckbox.ID()].Send(darwin.RegisterSelector("state")); !state.IsNil() {
		t.Errorf("queued checkbox state = %v, want off", state.Ptr())
	}
}

// TestMenuBuildRetention keeps history bounded: the menu on screen and the one
// it replaced stay addressable, older ones are dropped.
func TestMenuBuildRetention(t *testing.T) {
	tray := &darwinTray{}

	for i := 0; i < menuBuildRetention+3; i++ {
		build := newMenuBuild()
		tray.menuMu.Lock()
		tray.adoptBuildLocked(build)
		tray.menuMu.Unlock()
	}

	tray.menuMu.Lock()
	n := len(tray.builds)
	tray.menuMu.Unlock()
	if n != menuBuildRetention {
		t.Fatalf("retained builds = %d, want %d", n, menuBuildRetention)
	}
}

// TestStageBuild_QueuesWhileMenuOpen covers the "publish or queue" decision
// without a status item: a rebuild that arrives while a menu is on screen is
// queued, and the menu is published when it closes.
func TestStageBuild_QueuesWhileMenuOpen(t *testing.T) {
	tray := newTestDarwinTray(t)

	first := NewMenu()
	first.Add("First", nil)
	opened, err := tray.buildMenuTree(first)
	if err != nil {
		t.Fatalf("build menu: %v", err)
	}

	tray.menuMu.Lock()
	tray.menuOpen = true
	attach := tray.stageBuildLocked(opened)
	pending := tray.pending
	builds := len(tray.builds)
	tray.menuMu.Unlock()

	if attach {
		t.Error("build attached while a menu was on screen")
	}
	if pending != opened {
		t.Error("build not queued behind the open menu")
	}
	if builds != 0 {
		t.Errorf("published %d builds while a menu was on screen", builds)
	}

	// The newest rebuild wins.
	second := NewMenu()
	second.Add("Second", nil)
	next, err := tray.buildMenuTree(second)
	if err != nil {
		t.Fatalf("build second menu: %v", err)
	}
	tray.menuMu.Lock()
	tray.stageBuildLocked(next)
	queued := tray.pending
	tray.menuMu.Unlock()
	if queued != next {
		t.Error("superseded rebuild is still queued")
	}

	// Closing the menu publishes it.
	tray.menuDidClose(opened.menu)
	if got := tray.currentMenu(); got.Ptr() != next.menu.Ptr() {
		t.Fatalf("queued build was not published: %#x", got.Ptr())
	}

	// With nothing on screen a rebuild is published and attached at once.
	third := NewMenu()
	third.Add("Third", nil)
	latest, err := tray.buildMenuTree(third)
	if err != nil {
		t.Fatalf("build third menu: %v", err)
	}
	tray.menuMu.Lock()
	attach = tray.stageBuildLocked(latest)
	current := tray.currentBuildLocked()
	tray.menuMu.Unlock()

	if !attach {
		t.Error("build not attached while no menu was on screen")
	}
	if current != latest {
		t.Error("build not published while no menu was on screen")
	}
}

// TestClickSurvivesRebuildsDuringFadeout covers the window between
// menuDidClose: and the clicked item's action: a menu tree rebuilt during the
// fade-out must not evict the menu the click came from.
func TestClickSurvivesRebuildsDuringFadeout(t *testing.T) {
	tray := newTestDarwinTray(t)

	var fired []string
	menuA := NewMenu()
	vanishing := menuA.Add("View Logs", func() { fired = append(fired, "view logs") })

	displayed, err := tray.buildMenuTree(menuA)
	if err != nil {
		t.Fatalf("build menu A: %v", err)
	}
	tray.menuMu.Lock()
	tray.adoptBuildLocked(displayed)
	tray.menuOpen = true
	tray.menuMu.Unlock()

	rebuild := NewMenu()
	rebuild.Add("Kept", nil)
	queued, err := tray.buildMenuTree(rebuild)
	if err != nil {
		t.Fatalf("build rebuild: %v", err)
	}
	tray.menuMu.Lock()
	tray.pending = queued
	tray.menuMu.Unlock()

	// AppKit closes the menu, which publishes the rebuild; the action of the
	// clicked item has not been delivered yet.
	tray.menuDidClose(displayed.menu)

	// Several more rebuilds land during the fade-out.
	for i := 0; i < 3; i++ {
		menu := NewMenu()
		menu.Add("During fade", nil)
		build, err := tray.buildMenuTree(menu)
		if err != nil {
			t.Fatalf("build during fade: %v", err)
		}
		tray.menuMu.Lock()
		attach := tray.stageBuildLocked(build)
		tray.menuMu.Unlock()
		if !attach {
			t.Fatal("rebuild queued although no menu was on screen")
		}
	}

	// The action arrives for the menu that was on screen.
	click(t, tray, displayed.items[vanishing.ID()])
	if len(fired) != 1 || fired[0] != "view logs" {
		t.Fatalf("fired %v, want [view logs]", fired)
	}

	// The next open trims the history back to the normal retention.
	tray.menuWillOpen()
	tray.menuMu.Lock()
	retained := len(tray.builds)
	tray.menuMu.Unlock()
	if retained != menuBuildRetention {
		t.Errorf("retained %d builds after an open, want %d", retained, menuBuildRetention)
	}
}

// TestUpdateItem_OutsideTrackedMenus_IsNoop covers the early returns of
// UpdateItem: a tray without a click target, and an item that belongs to no
// tracked menu. Both must return before the main-thread hop.
func TestUpdateItem_OutsideTrackedMenus_IsNoop(t *testing.T) {
	if err := (&darwinTray{}).UpdateItem(NewMenu().Add("Stray", nil)); err != nil {
		t.Fatalf("UpdateItem without a target: %v", err)
	}

	tray := newTestDarwinTray(t)

	menu := NewMenu()
	shown := menu.Add("Shown", nil)
	build, err := tray.buildMenuTree(menu)
	if err != nil {
		t.Fatalf("build menu: %v", err)
	}
	tray.menuMu.Lock()
	tray.adoptBuildLocked(build)
	tray.menuMu.Unlock()

	// A tracked item would go through the main-thread hop, which needs a
	// running event loop; that path is covered by applyItemUpdate above.
	if !tray.tracksItem(shown.ID()) {
		t.Error("item of the current menu is not tracked")
	}

	stray := NewMenu().Add("Stray", nil)
	if err := tray.UpdateItem(stray); err != nil {
		t.Fatalf("UpdateItem for an untracked item: %v", err)
	}
}

// TestDestroyIsIdempotent covers repeated and concurrent Destroy calls: the
// first one closes the ops queue before returning — later pushes are
// rejected and the cleanup is scheduled exactly once — and the drain runs
// that cleanup after dropping the rest of the batch. applyPendingUpdates
// plays the main thread's drainUpdates: pass, since the test has no run
// loop.
func TestDestroyIsIdempotent(t *testing.T) {
	tray := newTestDarwinTray(t)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tray.Destroy()
		}()
	}
	wg.Wait()
	tray.Destroy() // a sequential repeat must also be a no-op

	// Destroy closed the queue before returning: pushes are rejected, and
	// exactly one cleanup was scheduled for the drain.
	if _, ok := tray.pendingOps.push(func() {}, func() {}); ok {
		t.Error("push after Destroy was accepted")
	}
	tray.pendingOps.mu.Lock()
	cleanup := tray.pendingOps.cleanup
	tray.pendingOps.mu.Unlock()
	if cleanup == nil {
		t.Fatal("Destroy did not schedule the cleanup")
	}

	tray.applyPendingUpdates()

	// The drain ran the cleanup once and cleared the slot.
	tray.pendingOps.mu.Lock()
	cleanup = tray.pendingOps.cleanup
	queued := len(tray.pendingOps.ops)
	tray.pendingOps.mu.Unlock()
	if cleanup != nil {
		t.Error("cleanup still scheduled after the drain")
	}
	if queued != 0 {
		t.Errorf("%d ops left in the queue after the drain", queued)
	}
	tray.uiMu.Lock()
	target := tray.target
	tray.uiMu.Unlock()
	if !target.IsNil() {
		t.Error("Destroy did not release the click target")
	}
	if !tray.pendingOps.isClosed() {
		t.Error("ops queue not closed after Destroy")
	}

	// A further Destroy finds the released target and returns before
	// touching the queue; the next drain has nothing left to run.
	tray.Destroy()
	tray.applyPendingUpdates()
	tray.pendingOps.mu.Lock()
	cleanup = tray.pendingOps.cleanup
	tray.pendingOps.mu.Unlock()
	if cleanup != nil {
		t.Error("cleanup rescheduled by a repeated Destroy")
	}
}

// mainThreadFuncs hands funcs to the process main thread. The package's
// init locks the main goroutine to it, so TestMain serves them there while
// m.Run executes the tests on another goroutine.
var mainThreadFuncs = make(chan func())

func TestMain(m *testing.M) {
	exit := make(chan int)
	go func() { exit <- m.Run() }()
	for {
		select {
		case f := <-mainThreadFuncs:
			f()
		case code := <-exit:
			os.Exit(code)
		}
	}
}

// onMainThread runs f on the process main thread and waits for it.
func onMainThread(f func()) {
	done := make(chan struct{})
	mainThreadFuncs <- func() { defer close(done); f() }
	<-done
}

// markTrayCreated gives the test tray a non-nil button so the setter
// prechecks pass; the queued ops never run, so the handle is only read.
func markTrayCreated(tray *darwinTray) {
	tray.uiMu.Lock()
	tray.btn = tray.target
	tray.uiMu.Unlock()
}

// TestDestroyRejectsMainThreadSetter is the review regression: Destroy used
// to queue the cleanup and return with the queue still open, so a setter on
// the main thread ran inline before the drain. The close now happens inside
// Destroy, so the setter is dropped even on the main thread.
func TestDestroyRejectsMainThreadSetter(t *testing.T) {
	tray := newTestDarwinTray(t)
	markTrayCreated(tray)

	var onMain, ran bool
	var err error
	onMainThread(func() {
		onMain = isMainThread()
		tray.Destroy()
		tray.runOnMain(func() { ran = true })
		err = tray.SetTooltip("after")
	})

	if !onMain {
		t.Error("onMainThread did not run on the main thread")
	}
	if ran {
		t.Error("runOnMain op ran after Destroy")
	}
	if err != nil {
		t.Errorf("SetTooltip after Destroy: %v", err)
	}
	if !tray.pendingOps.isClosed() {
		t.Error("ops queue not closed after Destroy")
	}

	// The drain still runs the scheduled cleanup on this pass.
	tray.applyPendingUpdates()
	tray.uiMu.Lock()
	target := tray.target
	tray.uiMu.Unlock()
	if !target.IsNil() {
		t.Error("Destroy did not release the click target")
	}
}

// TestDestroyRejectsBackgroundSetterWithoutRunLoop covers the other review
// case: with no run loop draining the queue, a setter after Remove used to
// be accepted and block forever on its done channel. The close inside
// Destroy rejects it before it is queued, so the call returns at once.
func TestDestroyRejectsBackgroundSetterWithoutRunLoop(t *testing.T) {
	tray := newTestDarwinTray(t)
	markTrayCreated(tray)

	tray.Destroy()

	var ran bool
	var err error
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		tray.runOnMain(func() { ran = true })
		err = tray.SetTooltip("after")
	}()

	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("setter after Destroy blocked")
	}

	if ran {
		t.Error("runOnMain op ran after Destroy")
	}
	if err != nil {
		t.Errorf("SetTooltip after Destroy: %v", err)
	}
	tray.pendingOps.mu.Lock()
	queued := len(tray.pendingOps.ops)
	tray.pendingOps.mu.Unlock()
	if queued != 0 {
		t.Errorf("%d ops queued after Destroy", queued)
	}
}

// TestDestroyReleasesWaiters covers a caller already blocked on its done
// channel when Destroy lands with no run loop: the close inside Destroy
// releases it without any drain.
func TestDestroyReleasesWaiters(t *testing.T) {
	tray := newTestDarwinTray(t)

	var ran bool
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		tray.runOnMain(func() { ran = true })
	}()

	// Wait until the op is actually queued behind the missing run loop.
	deadline := time.Now().Add(5 * time.Second)
	for {
		tray.pendingOps.mu.Lock()
		n := len(tray.pendingOps.ops)
		tray.pendingOps.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("runOnMain op was not queued")
		}
		time.Sleep(time.Millisecond)
	}

	tray.Destroy()

	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("Destroy did not release the queued waiter")
	}
	if ran {
		t.Error("queued op ran without a drain")
	}
}

// TestDarwinMenuOpenCloseHooks verifies that NSMenuDelegate menuWillOpen: and
// menuDidClose: fire OnMenuOpen and OnMenuClose outside menuMu and in AppKit's
// open -> close -> click order.
func TestDarwinMenuOpenCloseHooks(t *testing.T) {
	tray := newTestDarwinTray(t)

	var callbacks Callbacks
	tray.callbacks = &callbacks

	var events []string
	menu := NewMenu()
	item := menu.Add("Action", func() { events = append(events, "click") })

	build, err := tray.buildMenuTree(menu)
	if err != nil {
		t.Fatalf("build menu: %v", err)
	}
	tray.menuMu.Lock()
	tray.adoptBuildLocked(build)
	tray.menuMu.Unlock()

	callbacks.SetOnMenuOpen(func() {
		// Reading tray state through menuMu verifies the hook runs outside the lock.
		if !tray.tracksItem(item.ID()) {
			t.Error("item should be tracked when OnMenuOpen runs")
		}
		events = append(events, "open")
	})
	callbacks.SetOnMenuClose(func() {
		if tray.currentMenu().IsNil() {
			t.Error("current menu should remain reachable when OnMenuClose runs")
		}
		events = append(events, "close")
	})

	// Deliver delegate callbacks through ObjC selectors just as AppKit does.
	tray.target.SendPtr(darwinSels.menuWillOpen, build.menu.Ptr())
	tray.target.SendPtr(darwinSels.menuDidClose, build.menu.Ptr())
	click(t, tray, build.items[item.ID()])

	want := []string{"open", "close", "click"}
	if len(events) != len(want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("events[%d] = %q, want %q (all: %v)", i, events[i], want[i], events)
		}
	}

	// Clearing callbacks or having nil callbacks must be a no-op.
	callbacks.SetOnMenuOpen(nil)
	callbacks.SetOnMenuClose(nil)
	tray.target.SendPtr(darwinSels.menuWillOpen, build.menu.Ptr())
	tray.target.SendPtr(darwinSels.menuDidClose, build.menu.Ptr())
	if len(events) != len(want) {
		t.Fatalf("events after clearing hooks = %v, want %v", events, want)
	}

	tray.callbacks = nil
	tray.target.SendPtr(darwinSels.menuWillOpen, build.menu.Ptr())
	tray.target.SendPtr(darwinSels.menuDidClose, build.menu.Ptr())
}
