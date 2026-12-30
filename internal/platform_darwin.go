//go:build darwin

package internal

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"

	"github.com/gogpu/systray/internal/darwin"
)

// NSVariableStatusItemLength tells NSStatusBar to size the item to fit its content.
const nsVariableStatusItemLength = -1.0

// NSApplicationActivationPolicyAccessory creates an app without dock icon.
// Systray apps typically run as accessories, not as regular dock-visible apps.
const nsApplicationActivationPolicyAccessory = 1

// Selectors used by the darwin tray implementation.
// Registered lazily on first use.
var darwinSels struct {
	once sync.Once

	// NSObject
	alloc   darwin.SEL
	init    darwin.SEL
	release darwin.SEL
	retain  darwin.SEL

	// NSKeyValueObserving
	addObserverForKeyPath    darwin.SEL // addObserver:forKeyPath:options:context:
	removeObserverForKeyPath darwin.SEL // removeObserver:forKeyPath:

	// NSView / NSAppearance
	effectiveAppearance               darwin.SEL
	bestMatchFromAppearancesWithNames darwin.SEL // bestMatchFromAppearancesWithNames:

	// NSArray / NSString
	arrayWithObjectsCount darwin.SEL // arrayWithObjects:count:
	isEqualToString       darwin.SEL // isEqualToString:

	// NSApplication
	sharedApplication     darwin.SEL
	setActivationPolicy   darwin.SEL
	run                   darwin.SEL
	stop                  darwin.SEL
	finishLaunching       darwin.SEL
	nextEventMatchingMask darwin.SEL // nextEventMatchingMask:untilDate:inMode:dequeue:
	sendEvent             darwin.SEL

	// NSStatusBar
	systemStatusBar   darwin.SEL
	statusItemWithLen darwin.SEL // statusItemWithLength:
	removeStatusItem  darwin.SEL // removeStatusItem:

	// NSStatusItem
	button  darwin.SEL
	setMenu darwin.SEL // setMenu:

	// NSStatusBarButton (NSButton subclass)
	setImage   darwin.SEL // setImage:
	setToolTip darwin.SEL // setToolTip:
	setTarget  darwin.SEL // setTarget:
	setAction  darwin.SEL // setAction:

	// NSImage
	initWithData darwin.SEL // initWithData:
	setSize      darwin.SEL // setSize:
	setTemplate  darwin.SEL // setTemplate:

	// NSMenu
	initWithTitle               darwin.SEL
	setAutoenablesItems         darwin.SEL // setAutoenablesItems:
	addItem                     darwin.SEL // addItem:
	separatorItem               darwin.SEL
	setSubmenu                  darwin.SEL // setSubmenu:
	initWithTitleActionKeyEquiv darwin.SEL // initWithTitle:action:keyEquivalent:
	setState                    darwin.SEL // setState:
	setEnabled                  darwin.SEL // setEnabled:
	setDelegate                 darwin.SEL // setDelegate:
	menuWillOpen                darwin.SEL // NSMenuDelegate
	menuDidClose                darwin.SEL // NSMenuDelegate

	// NSMenuItem
	menu darwin.SEL // menu (the NSMenu the item belongs to)

	// NSObject main-thread dispatch
	performSelectorOnMainThread darwin.SEL // performSelectorOnMainThread:withObject:waitUntilDone:
	drainUpdates                darwin.SEL // drainUpdates: (GoSystrayTarget)

	// NSThread
	isMainThread darwin.SEL // +[NSThread isMainThread]

	// NSDate
	distantPast   darwin.SEL
	distantFuture darwin.SEL

	// NSUserNotificationCenter
	defaultUserNotificationCenter darwin.SEL
	deliverNotification           darwin.SEL // deliverNotification:

	// NSUserNotification
	setTitle           darwin.SEL // setTitle:
	setInformativeText darwin.SEL // setInformativeText:
}

// Classes used by the darwin tray implementation.
var darwinClasses struct {
	once sync.Once

	NSApplication            darwin.Class
	NSStatusBar              darwin.Class
	NSImage                  darwin.Class
	NSMenu                   darwin.Class
	NSMenuItem               darwin.Class
	NSDate                   darwin.Class
	NSAutoreleasePool        darwin.Class
	NSUserNotificationCenter darwin.Class
	NSUserNotification       darwin.Class
	NSThread                 darwin.Class
	NSArray                  darwin.Class
}

func initDarwinSels() {
	darwinSels.once.Do(func() {
		// NSObject
		darwinSels.alloc = darwin.RegisterSelector("alloc")
		darwinSels.init = darwin.RegisterSelector("init")
		darwinSels.release = darwin.RegisterSelector("release")
		darwinSels.retain = darwin.RegisterSelector("retain")

		// NSKeyValueObserving
		darwinSels.addObserverForKeyPath = darwin.RegisterSelector(
			"addObserver:forKeyPath:options:context:")
		darwinSels.removeObserverForKeyPath = darwin.RegisterSelector(
			"removeObserver:forKeyPath:")

		// NSView / NSAppearance
		darwinSels.effectiveAppearance = darwin.RegisterSelector("effectiveAppearance")
		darwinSels.bestMatchFromAppearancesWithNames = darwin.RegisterSelector(
			"bestMatchFromAppearancesWithNames:")

		// NSArray / NSString
		darwinSels.arrayWithObjectsCount = darwin.RegisterSelector("arrayWithObjects:count:")
		darwinSels.isEqualToString = darwin.RegisterSelector("isEqualToString:")

		// NSApplication
		darwinSels.sharedApplication = darwin.RegisterSelector("sharedApplication")
		darwinSels.setActivationPolicy = darwin.RegisterSelector("setActivationPolicy:")
		darwinSels.run = darwin.RegisterSelector("run")
		darwinSels.stop = darwin.RegisterSelector("stop:")
		darwinSels.finishLaunching = darwin.RegisterSelector("finishLaunching")
		darwinSels.nextEventMatchingMask = darwin.RegisterSelector(
			"nextEventMatchingMask:untilDate:inMode:dequeue:")
		darwinSels.sendEvent = darwin.RegisterSelector("sendEvent:")

		// NSStatusBar
		darwinSels.systemStatusBar = darwin.RegisterSelector("systemStatusBar")
		darwinSels.statusItemWithLen = darwin.RegisterSelector("statusItemWithLength:")
		darwinSels.removeStatusItem = darwin.RegisterSelector("removeStatusItem:")

		// NSStatusItem
		darwinSels.button = darwin.RegisterSelector("button")
		darwinSels.setMenu = darwin.RegisterSelector("setMenu:")

		// NSStatusBarButton (NSButton)
		darwinSels.setImage = darwin.RegisterSelector("setImage:")
		darwinSels.setToolTip = darwin.RegisterSelector("setToolTip:")
		darwinSels.setTarget = darwin.RegisterSelector("setTarget:")
		darwinSels.setAction = darwin.RegisterSelector("setAction:")

		// NSImage
		darwinSels.initWithData = darwin.RegisterSelector("initWithData:")
		darwinSels.setSize = darwin.RegisterSelector("setSize:")
		darwinSels.setTemplate = darwin.RegisterSelector("setTemplate:")

		// NSMenu
		darwinSels.initWithTitle = darwin.RegisterSelector("initWithTitle:")
		darwinSels.setAutoenablesItems = darwin.RegisterSelector("setAutoenablesItems:")
		darwinSels.addItem = darwin.RegisterSelector("addItem:")
		darwinSels.separatorItem = darwin.RegisterSelector("separatorItem")
		darwinSels.setSubmenu = darwin.RegisterSelector("setSubmenu:")
		darwinSels.initWithTitleActionKeyEquiv = darwin.RegisterSelector(
			"initWithTitle:action:keyEquivalent:")
		darwinSels.setState = darwin.RegisterSelector("setState:")
		darwinSels.setEnabled = darwin.RegisterSelector("setEnabled:")
		darwinSels.setDelegate = darwin.RegisterSelector("setDelegate:")
		darwinSels.menuWillOpen = darwin.RegisterSelector("menuWillOpen:")
		darwinSels.menuDidClose = darwin.RegisterSelector("menuDidClose:")

		// NSMenuItem
		darwinSels.menu = darwin.RegisterSelector("menu")

		darwinSels.performSelectorOnMainThread = darwin.RegisterSelector(
			"performSelectorOnMainThread:withObject:waitUntilDone:")
		darwinSels.drainUpdates = darwin.RegisterSelector("drainUpdates:")

		// NSThread
		darwinSels.isMainThread = darwin.RegisterSelector("isMainThread")

		// NSDate
		darwinSels.distantPast = darwin.RegisterSelector("distantPast")
		darwinSels.distantFuture = darwin.RegisterSelector("distantFuture")

		// NSUserNotificationCenter
		darwinSels.defaultUserNotificationCenter = darwin.RegisterSelector(
			"defaultUserNotificationCenter")
		darwinSels.deliverNotification = darwin.RegisterSelector("deliverNotification:")

		// NSUserNotification
		darwinSels.setTitle = darwin.RegisterSelector("setTitle:")
		darwinSels.setInformativeText = darwin.RegisterSelector("setInformativeText:")
	})
}

func initDarwinClasses() {
	darwinClasses.once.Do(func() {
		darwinClasses.NSApplication = darwin.GetClass("NSApplication")
		darwinClasses.NSStatusBar = darwin.GetClass("NSStatusBar")
		darwinClasses.NSImage = darwin.GetClass("NSImage")
		darwinClasses.NSMenu = darwin.GetClass("NSMenu")
		darwinClasses.NSMenuItem = darwin.GetClass("NSMenuItem")
		darwinClasses.NSDate = darwin.GetClass("NSDate")
		darwinClasses.NSAutoreleasePool = darwin.GetClass("NSAutoreleasePool")
		darwinClasses.NSUserNotificationCenter = darwin.GetClass("NSUserNotificationCenter")
		darwinClasses.NSUserNotification = darwin.GetClass("NSUserNotification")
		darwinClasses.NSThread = darwin.GetClass("NSThread")
		darwinClasses.NSArray = darwin.GetClass("NSArray")
	})
}

// appearanceObjects holds the Foundation objects used to observe and classify
// the status bar button's effective appearance. They are created once and
// retained for the lifetime of the process.
var appearanceObjects struct {
	once sync.Once

	keyPath    darwin.ID // @"effectiveAppearance"
	darkName   darwin.ID // NSAppearanceNameDarkAqua
	candidates darwin.ID // @[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]

	// names backs the C array passed to arrayWithObjects:count:. It is a
	// package-level variable so its address stays valid during the call.
	names [2]uintptr
}

func initAppearanceObjects() {
	appearanceObjects.once.Do(func() {
		initDarwinSels()
		initDarwinClasses()

		// The NSAppearanceName* constants are NSStrings whose values equal
		// their identifiers.
		appearanceObjects.keyPath = darwin.NewNSString("effectiveAppearance")
		lightName := darwin.NewNSString("NSAppearanceNameAqua")
		if !lightName.IsNil() {
			defer lightName.Send(darwinSels.release)
		}
		appearanceObjects.darkName = darwin.NewNSString("NSAppearanceNameDarkAqua")
		if lightName.IsNil() || appearanceObjects.darkName.IsNil() {
			return
		}

		appearanceObjects.names = [2]uintptr{lightName.Ptr(), appearanceObjects.darkName.Ptr()}
		// [NSArray arrayWithObjects:names count:2] returns an autoreleased
		// array that retains its elements; retain the array so it outlives any
		// autorelease pool, then let the deferred release drop our +1 on
		// lightName since only the array needs to keep it alive.
		candidates := darwin.MsgSendPtrPtr(darwin.ID(darwinClasses.NSArray),
			darwinSels.arrayWithObjectsCount,
			uintptr(unsafe.Pointer(&appearanceObjects.names[0])), 2)
		if candidates.IsNil() {
			return
		}
		candidates.Send(darwinSels.retain)
		appearanceObjects.candidates = candidates
	})
}

// isDarkAppearance reports whether view is drawn with a dark appearance.
//
// For a status bar button this reflects the menu bar's actual appearance,
// which depends not only on the system Light/Dark setting but also (since
// macOS 11) on the desktop picture behind the translucent menu bar.
func isDarkAppearance(view darwin.ID) bool {
	initAppearanceObjects()
	if view.IsNil() || appearanceObjects.candidates.IsNil() {
		return false
	}

	// [[view effectiveAppearance] bestMatchFromAppearancesWithNames:candidates]
	appearance := view.Send(darwinSels.effectiveAppearance)
	if appearance.IsNil() {
		return false
	}
	best := appearance.SendPtr(darwinSels.bestMatchFromAppearancesWithNames,
		appearanceObjects.candidates.Ptr())
	if best.IsNil() {
		return false
	}

	// isEqualToString: returns a BOOL in the low byte of the result register;
	// the remaining bits are unspecified.
	return best.SendPtr(darwinSels.isEqualToString, appearanceObjects.darkName.Ptr())&0xff != 0
}

// darwinTray implements PlatformTray using NSStatusBar/NSStatusItem.
type darwinTray struct {
	statusBar darwin.ID // [NSStatusBar systemStatusBar]; set once in Create

	// uiMu guards the AppKit object fields below. Worker goroutines read
	// them for prechecks while the main thread rewrites them in
	// Show/Hide/destroyOnMainThread and SetIcon/SetTemplateIcon/SetDarkModeIcon
	// update icon state, so every access takes uiMu. It is never held while
	// acquiring pendingOps.mu or menuMu, and AppKit sends happen after it
	// is released.
	uiMu         sync.Mutex
	statusItem   darwin.ID // NSStatusItem
	btn          darwin.ID // NSStatusBarButton (from [statusItem button])
	target       darwin.ID // GoSystrayTarget instance for click action routing
	iconData     []byte    // stored PNG for recovery after Hide/Show
	iconDark     []byte    // optional PNG used when the menu bar is dark
	iconTemplate bool      // iconData is a template image

	// observingAppearance is true while target observes btn's
	// effectiveAppearance via KVO. Touched only on the main thread (inside
	// runOnMain ops and destroyOnMainThread).
	observingAppearance bool

	// beforeKVODispatch is a test-only hook invoked by handleAppearanceKVO
	// while holding trayRegistryMu.RLock, right before enqueueing on pendingOps.
	beforeKVODispatch func()

	callbacks *Callbacks

	// menuMu guards the menu bookkeeping below.
	//
	// builds holds the menu trees built by SetMenu, newest first. A build is
	// immutable once published and stays registered for as long as AppKit may
	// still deliver a click from it: builds[0] is the menu attached to the
	// status item, and builds[1] is the one it replaced, which is still needed
	// while the action of a click on it is being delivered. A click is resolved
	// against the build that owns the clicked NSMenuItem, never against "the
	// current menu", so a rebuild can never renumber the menu on screen.
	//
	// While a menu is on screen a rebuild is queued in pending and published by
	// menuDidClose:. That keeps the menu attached to the status item stable for
	// the whole interaction; dispatch does not depend on it.
	menuMu   sync.Mutex
	builds   []*menuBuild
	menuOpen bool       // an NSMenu is on screen right now
	pending  *menuBuild // newest SetMenu queued behind the open menu

	pendingOps *opsQueue // main-thread dispatch for all platform work
}

// menuBuild is one built NSMenu tree together with the lookup tables that
// describe it. A build with a nil menu is a SetMenu(nil): it carries no menu
// and no items, and publishing it detaches the menu from the status item.
type menuBuild struct {
	menu    darwin.ID            // root NSMenu
	actions map[uint32]func()    // item.ID() -> callback
	items   map[uint32]darwin.ID // item.ID() -> NSMenuItem handle (incl. submenus)
	menus   map[uintptr]struct{} // every NSMenu handle of this build, root and submenus

	// awaitingClick marks the build that was on screen when the menu closed.
	// AppKit delivers menuDidClose: before the clicked item's action, so this
	// build can still receive a click after it was replaced and must not be
	// dropped by a rebuild that lands before that action.
	awaitingClick bool
}

// menuBuildRetention is how many built menus normally stay registered for click
// resolution: the menu on screen and the one it replaced. A build that is
// awaiting its click is kept on top of that until the next menu opens.
const menuBuildRetention = 2

func newMenuBuild() *menuBuild {
	return &menuBuild{
		actions: make(map[uint32]func()),
		items:   make(map[uint32]darwin.ID),
		menus:   make(map[uintptr]struct{}),
	}
}

// goSystrayTargetClass is the custom ObjC class registered once for click handling.
var (
	goSystrayTargetClass     darwin.Class
	goSystrayTargetClassOnce sync.Once
	errGoSystrayTargetClass  error
)

// trayRegistry maps GoSystrayTarget ObjC instance pointer to the owning darwinTray.
// In ObjC callbacks, the `self` parameter identifies which target fired,
// allowing correct routing when multiple trays exist.
var (
	trayRegistryMu  sync.RWMutex
	trayRegistryMap = make(map[uintptr]*darwinTray)
	runningNSApp    darwin.ID
)

// NewPlatformTray creates a macOS system tray implementation.
func NewPlatformTray(callbacks *Callbacks) PlatformTray {
	return &darwinTray{
		callbacks:  callbacks,
		pendingOps: newOpsQueue(),
	}
}

// ensureNSApplicationLaunched initializes the shared NSApplication and
// finishes launching it before any NSStatusItem is created. Creating a
// status item before the app launch completes crashes with a
// "CGSConnectionByID" assertion (known macOS pattern: status items must not
// be created before applicationDidFinishLaunching). All steps are idempotent,
// safe to call from Create() and Run().
func ensureNSApplicationLaunched() {
	initDarwinSels()
	initDarwinClasses()

	// Get or create the shared NSApplication.
	nsApp := darwinClasses.NSApplication.Send(darwinSels.sharedApplication)
	if nsApp.IsNil() {
		return
	}

	// Set activation policy to accessory (no dock icon for tray-only apps).
	nsApp.SendInt(darwinSels.setActivationPolicy, nsApplicationActivationPolicyAccessory)

	// Finish launching is required before the event loop can process events
	// and before the window-server connection is available for UI objects.
	nsApp.Send(darwinSels.finishLaunching)
}

// Create initializes the NSStatusBar item and sets up click handling.
func (t *darwinTray) Create() error {
	// NSApplication must be launched before creating the status item;
	// otherwise AppKit aborts in CGSConnectionByID when the process has no
	// window-server connection yet.
	ensureNSApplicationLaunched()

	// Get the system status bar.
	t.statusBar = darwinClasses.NSStatusBar.Send(darwinSels.systemStatusBar)
	if t.statusBar.IsNil() {
		return errors.New("darwin: failed to get NSStatusBar")
	}

	// Create status item with variable length.
	// [statusBar statusItemWithLength:NSVariableStatusItemLength]
	statusItem := t.statusBar.SendDouble(darwinSels.statusItemWithLen, nsVariableStatusItemLength)
	if statusItem.IsNil() {
		return errors.New("darwin: failed to create NSStatusItem")
	}
	t.uiMu.Lock()
	t.statusItem = statusItem
	t.uiMu.Unlock()

	// Get the button associated with the status item.
	btn := statusItem.Send(darwinSels.button)
	if btn.IsNil() {
		return errors.New("darwin: NSStatusItem has no button")
	}
	t.uiMu.Lock()
	t.btn = btn
	t.uiMu.Unlock()

	// Register custom ObjC target class for click action routing.
	targetClass, err := registerGoSystrayTarget()
	if err != nil {
		return fmt.Errorf("darwin: register target class: %w", err)
	}

	// Create an instance of the target and set it on the button.
	target := darwin.ID(targetClass).Send(darwinSels.alloc)
	target = target.Send(darwinSels.init)
	if target.IsNil() {
		return errors.New("darwin: failed to create GoSystrayTarget")
	}
	t.uiMu.Lock()
	t.target = target
	t.uiMu.Unlock()

	// Register in tray registry so ObjC callbacks can route to this instance.
	trayRegistryMu.Lock()
	trayRegistryMap[target.Ptr()] = t
	trayRegistryMu.Unlock()

	// Set the button's target to our GoSystrayTarget instance and its action
	// to the trayClicked: selector. When the user clicks the status item
	// button, the ObjC runtime sends trayClicked: to our target.
	btn.SendPtr(darwinSels.setTarget, target.Ptr())
	trayClickedSel := darwin.RegisterSelector("trayClicked:")
	btn.SendPtr(darwinSels.setAction, uintptr(trayClickedSel))

	return nil
}

// registerGoSystrayTarget creates a custom ObjC class "GoSystrayTarget" that
// handles button click actions. The class is created once and reused.
func registerGoSystrayTarget() (darwin.Class, error) {
	goSystrayTargetClassOnce.Do(func() {
		initDarwinSels()

		nsObjectClass := darwin.GetClass("NSObject")
		if nsObjectClass == 0 {
			errGoSystrayTargetClass = darwin.ErrClassNotFound
			return
		}

		cls := darwin.AllocateClassPair(nsObjectClass, "GoSystrayTarget")
		if cls == 0 {
			errGoSystrayTargetClass = errors.New("darwin: failed to allocate GoSystrayTarget class")
			return
		}

		// Add trayClicked: method — called when the status bar button is clicked.
		// ObjC signature: -(void)trayClicked:(id)sender → "v@:@"
		trayClickedIMP := ffi.NewCallback(func(self, sel, sender uintptr) uintptr {
			trayRegistryMu.RLock()
			t := trayRegistryMap[self]
			trayRegistryMu.RUnlock()
			if t != nil && t.callbacks != nil {
				if fn := t.callbacks.OnClick; fn != nil {
					fn()
				}
			}
			return 0
		})
		darwin.ClassAddMethod(cls, darwin.RegisterSelector("trayClicked:"), trayClickedIMP, "v@:@")

		// Add menuItemClicked: method — called when a menu item is clicked.
		// The sender's tag is the item's stable MenuItem.ID() and its NSMenu
		// identifies the build it was created in, so the click is resolved
		// against the menu the item actually belongs to. AppKit sends
		// menuDidClose: before the item's action, so resolving against "the
		// current menu" would drop clicks that a rebuild replaced in between.
		// ObjC signature: -(void)menuItemClicked:(NSMenuItem*)sender → "v@:@"
		menuClickedIMP := ffi.NewCallback(func(self, sel, sender uintptr) uintptr {
			trayRegistryMu.RLock()
			t := trayRegistryMap[self]
			trayRegistryMu.RUnlock()
			if t == nil {
				return 0
			}
			tagSel := darwin.RegisterSelector("tag")
			tag := darwin.ID(sender).Send(tagSel)
			parent := darwin.ID(sender).Send(darwinSels.menu)

			if fn := t.callbackForMenu(parent.Ptr(), uint32(tag)); fn != nil {
				fn()
			}
			return 0
		})
		darwin.ClassAddMethod(cls, darwin.RegisterSelector("menuItemClicked:"), menuClickedIMP, "v@:@")

		// Add menuWillOpen:/menuDidClose: — NSMenuDelegate hooks that mark when a
		// menu is on screen. SetMenu queues a rebuild while a menu is open and
		// publishes it here, so the menu the user is interacting with is not
		// swapped underneath the pointer.
		// ObjC signature: -(void)menuWillOpen:(NSMenu*)menu → "v@:@"
		menuWillOpenIMP := ffi.NewCallback(func(self, sel, sender uintptr) uintptr {
			trayRegistryMu.RLock()
			t := trayRegistryMap[self]
			trayRegistryMu.RUnlock()
			if t != nil {
				t.menuWillOpen()
			}
			return 0
		})
		darwin.ClassAddMethod(cls, darwin.RegisterSelector("menuWillOpen:"), menuWillOpenIMP, "v@:@")

		// ObjC signature: -(void)menuDidClose:(NSMenu*)menu → "v@:@"
		menuDidCloseIMP := ffi.NewCallback(func(self, sel, sender uintptr) uintptr {
			trayRegistryMu.RLock()
			t := trayRegistryMap[self]
			trayRegistryMu.RUnlock()
			if t != nil {
				t.menuDidClose(darwin.ID(sender))
			}
			return 0
		})
		darwin.ClassAddMethod(cls, darwin.RegisterSelector("menuDidClose:"), menuDidCloseIMP, "v@:@")

		// Add drainUpdates: method — called on main thread via performSelectorOnMainThread.
		// Drains the pendingOps queue and applies AppKit changes safely.
		drainUpdatesIMP := ffi.NewCallback(func(self, sel, sender uintptr) uintptr {
			trayRegistryMu.RLock()
			t := trayRegistryMap[self]
			trayRegistryMu.RUnlock()
			if t != nil {
				t.applyPendingUpdates()
			}
			return 0
		})
		darwin.ClassAddMethod(cls, darwinSels.drainUpdates, drainUpdatesIMP, "v@:@")

		// Add observeValueForKeyPath:ofObject:change:context: — the KVO
		// callback, fired when the status bar button's effectiveAppearance
		// changes (e.g. light/dark switch or a new desktop picture).
		// KVO invokes this synchronously on whichever thread mutated the
		// observed property, so handleAppearanceKVO looks up the tray under
		// trayRegistryMu.RLock and enqueues the refresh onto pendingOps
		// (drainUpdates:) instead of touching AppKit inline.
		// ObjC signature: -(void)observeValueForKeyPath:(NSString*)keyPath
		//   ofObject:(id)object change:(NSDictionary*)change context:(void*)context
		//   → "v@:@@@^v"
		appearanceChangedIMP := ffi.NewCallback(func(self, sel, keyPath, object, change, context uintptr) uintptr {
			handleAppearanceKVO(self, object)
			return 0
		})
		darwin.ClassAddMethod(cls,
			darwin.RegisterSelector("observeValueForKeyPath:ofObject:change:context:"),
			appearanceChangedIMP, "v@:@@@^v")

		darwin.RegisterClassPair(cls)
		goSystrayTargetClass = cls
	})

	return goSystrayTargetClass, errGoSystrayTargetClass
}

// appearanceKVOBeforeLookup is a test-only hook invoked at entry to
// handleAppearanceKVO before acquiring trayRegistryMu.RLock.
var appearanceKVOBeforeLookup func()

// handleAppearanceKVO routes a KVO effectiveAppearance notification onto the
// tray's main-thread ops queue. It holds trayRegistryMu.RLock across
// postToMain so destroyOnMainThread's write lock waits for any in-flight
// callback before unregistering and releasing target; if teardown already
// ran, the map lookup misses and the callback returns without touching self.
func handleAppearanceKVO(self, object uintptr) {
	if hook := appearanceKVOBeforeLookup; hook != nil {
		hook()
	}

	trayRegistryMu.RLock()
	t := trayRegistryMap[self]
	if t == nil {
		trayRegistryMu.RUnlock()
		return
	}
	if t.beforeKVODispatch != nil {
		t.beforeKVODispatch()
	}
	t.enqueueAppearanceUpdate(darwin.ID(object))
	trayRegistryMu.RUnlock()
}

// enqueueAppearanceUpdate queues a main-thread icon refresh for a KVO
// appearance change on object. It never waits on the op's done channel: KVO
// callbacks may run on the main thread itself (waiting would deadlock) or on
// another thread that must not be stalled.
func (t *darwinTray) enqueueAppearanceUpdate(object darwin.ID) {
	_, _ = t.postToMain(func() {
		t.applyAppearanceUpdateOnMain(object)
	})
}

// applyAppearanceUpdateOnMain refreshes the tray icon when object is still the
// tray's current button and an icon is set. MUST be called on the main thread.
func (t *darwinTray) applyAppearanceUpdateOnMain(object darwin.ID) {
	t.uiMu.Lock()
	btn := t.btn
	hasIcon := len(t.iconData) > 0
	t.uiMu.Unlock()
	if btn.IsNil() || object != btn || !hasIcon {
		return
	}
	if err := t.applyIconOnMain(); err != nil {
		slog.Warn("darwin: icon update after appearance change", "err", err)
	}
}

// SetIcon sets the tray icon from PNG bytes.
// The image is resized to 22x22 points, the standard macOS menu bar icon size.
// If a dark mode icon is also set, the tray automatically switches between
// them based on the menu bar appearance.
func (t *darwinTray) SetIcon(png []byte) error {
	t.uiMu.Lock()
	statusItem, btn := t.statusItem, t.btn
	t.uiMu.Unlock()
	if statusItem.IsNil() || btn.IsNil() {
		return errors.New("darwin: tray not created")
	}

	var ret error
	t.runOnMain(func() {
		t.uiMu.Lock()
		t.iconData = png
		t.iconTemplate = false
		t.uiMu.Unlock()

		ret = t.applyIconOnMain()
	})

	return ret
}

// SetTemplateIcon sets a macOS template image. Template images are monochrome
// and the system automatically adjusts their appearance for the current menu
// bar style (light/dark).
func (t *darwinTray) SetTemplateIcon(png []byte) error {
	t.uiMu.Lock()
	statusItem, btn := t.statusItem, t.btn
	t.uiMu.Unlock()
	if statusItem.IsNil() || btn.IsNil() {
		return errors.New("darwin: tray not created")
	}

	var ret error
	t.runOnMain(func() {
		t.uiMu.Lock()
		t.iconData = png
		t.iconTemplate = true
		t.uiMu.Unlock()

		ret = t.applyIconOnMain()
	})

	return ret
}

// SetDarkModeIcon sets an alternative icon displayed when the menu bar has a
// dark appearance, for icons that cannot be expressed as a template image
// (e.g. colored icons). The tray switches between this icon and the one set
// by SetIcon whenever the menu bar appearance changes.
//
// The menu bar appearance is observed on the status bar button itself rather
// than derived from the system Dark Mode setting: since macOS 11 the menu bar
// is translucent and its appearance also depends on the desktop picture.
//
// Template icons adapt automatically, so the dark mode icon is ignored while
// a template icon is set. Passing nil or an empty slice disables switching.
func (t *darwinTray) SetDarkModeIcon(png []byte) error {
	t.uiMu.Lock()
	statusItem, btn := t.statusItem, t.btn
	t.uiMu.Unlock()
	if statusItem.IsNil() || btn.IsNil() {
		return errors.New("darwin: tray not created")
	}

	var ret error
	t.runOnMain(func() {
		t.uiMu.Lock()
		t.iconDark = png
		hasIcon := len(t.iconData) > 0
		t.uiMu.Unlock()

		t.setObservingAppearanceOnMain(len(png) > 0)

		if !hasIcon {
			return
		}
		ret = t.applyIconOnMain()
	})

	return ret
}

// applyIconOnMain sets the button image to the stored icon that matches the
// button's current effective appearance. MUST be called on the main thread.
func (t *darwinTray) applyIconOnMain() error {
	t.uiMu.Lock()
	btn := t.btn
	png, dark, template := t.iconData, t.iconDark, t.iconTemplate
	t.uiMu.Unlock()
	if btn.IsNil() {
		return nil // hidden or destroyed while the op was queued
	}

	if !template && len(dark) > 0 && isDarkAppearance(btn) {
		png = dark
	}

	nsImage := createNSImage(png, template)
	if nsImage.IsNil() {
		if template {
			return errors.New("darwin: failed to create template NSImage")
		}
		return errors.New("darwin: failed to create NSImage from PNG data")
	}
	defer nsImage.Send(darwinSels.release)

	// [button setImage:nsImage] — button retains the image; our +1 from
	// createNSImage is released on return.
	btn.SendPtr(darwinSels.setImage, nsImage.Ptr())

	return nil
}

// setObservingAppearanceOnMain adds or removes target as a KVO observer of the
// status bar button's effectiveAppearance. The observer must be removed before
// the button is released (Hide, Destroy). MUST be called on the main thread.
func (t *darwinTray) setObservingAppearanceOnMain(observe bool) {
	t.uiMu.Lock()
	btn, target := t.btn, t.target
	t.uiMu.Unlock()
	if observe == t.observingAppearance || btn.IsNil() || target.IsNil() {
		return
	}

	initAppearanceObjects()
	if appearanceObjects.keyPath.IsNil() {
		return
	}

	if observe {
		// [btn addObserver:target forKeyPath:@"effectiveAppearance" options:0 context:NULL]
		darwin.MsgSend4Ptr(btn, darwinSels.addObserverForKeyPath,
			target.Ptr(), appearanceObjects.keyPath.Ptr(), 0, 0)
	} else {
		// [btn removeObserver:target forKeyPath:@"effectiveAppearance"]
		darwin.MsgSendPtrPtr(btn, darwinSels.removeObserverForKeyPath,
			target.Ptr(), appearanceObjects.keyPath.Ptr())
	}
	t.observingAppearance = observe
}

// createNSImage creates an NSImage from PNG data, optionally marking it as
// a template image. The image is resized to 22x22 points.
// The caller owns the returned +1 reference and should release it after handing
// it to an AppKit object that retains it.
func createNSImage(png []byte, template bool) darwin.ID {
	initDarwinSels()
	initDarwinClasses()

	// Create NSData from the raw PNG bytes.
	nsData := darwin.NewNSData(png)
	if nsData.IsNil() {
		return 0
	}

	// [[NSImage alloc] initWithData:nsData]
	nsImage := darwinClasses.NSImage.Send(darwinSels.alloc)
	if nsImage.IsNil() {
		return 0
	}
	nsImage = nsImage.SendPtr(darwinSels.initWithData, nsData.Ptr())
	if nsImage.IsNil() {
		return 0
	}

	// [nsImage setSize:NSMakeSize(22, 22)] — standard menu bar icon size
	nsImage.SendSize(darwinSels.setSize, darwin.NSSize{Width: 22, Height: 22})

	// [nsImage setTemplate:YES] if requested
	if template {
		nsImage.SendBool(darwinSels.setTemplate, true)
	}

	return nsImage
}

// SetTooltip sets the hover tooltip text.
func (t *darwinTray) SetTooltip(text string) error {
	t.uiMu.Lock()
	btn := t.btn
	t.uiMu.Unlock()
	if btn.IsNil() {
		return errors.New("darwin: tray not created")
	}

	var ret error
	t.runOnMain(func() {
		t.uiMu.Lock()
		btn := t.btn
		t.uiMu.Unlock()
		if btn.IsNil() {
			return // hidden or destroyed while the op was queued
		}
		nsStr := darwin.NewNSString(text)
		if nsStr.IsNil() {
			ret = errors.New("darwin: failed to create NSString for tooltip")
			return
		}

		// [button setToolTip:nsString]
		btn.SendPtr(darwinSels.setToolTip, nsStr.Ptr())
	})

	return ret
}

// SetMenu builds an NSMenu from our Menu struct and attaches it to the status
// item. A nil (or empty) menu removes the menu, so a click on the status item
// fires trayClicked: instead.
//
// If a menu is currently on screen the new tree is built and queued instead of
// attached, and menuDidClose: publishes it: the menu the user is interacting
// with keeps its own NSMenu for the whole interaction. Click dispatch does not
// depend on that deferral, because a click is resolved through the NSMenuItem
// AppKit sends (see menuItemClicked:).
func (t *darwinTray) SetMenu(menu *Menu) error {
	t.uiMu.Lock()
	statusItem := t.statusItem
	t.uiMu.Unlock()
	if statusItem.IsNil() {
		return errors.New("darwin: tray not created")
	}

	var ret error
	t.runOnMain(func() {
		t.uiMu.Lock()
		statusItem := t.statusItem
		t.uiMu.Unlock()
		if statusItem.IsNil() {
			return // destroyed while the op was queued
		}

		// Build the tree before publishing it, so an in-flight click can never
		// observe a half-built build.
		build, err := t.buildMenuTree(menu)
		if err != nil {
			ret = err
			return
		}

		t.menuMu.Lock()
		attach := t.stageBuildLocked(build)
		t.menuMu.Unlock()

		if attach {
			t.attachMenu(build)
		}
	})

	return ret
}

// stageBuildLocked decides what happens to a freshly built menu: it is
// published when nothing is on screen, or queued behind the menu the user is
// interacting with. It reports whether the caller has to attach it to the
// status item. Caller must hold menuMu.
func (t *darwinTray) stageBuildLocked(build *menuBuild) (attach bool) {
	if t.menuOpen {
		// Publishing now would replace the menu the user is interacting with.
		// Keep it queued; the newest rebuild wins.
		t.pending = build
		return false
	}
	t.adoptBuildLocked(build)
	return true
}

// buildMenuTree builds the native menu tree for menu. A nil (or empty) menu
// builds a tree that carries no NSMenu: publishing it detaches the menu.
func (t *darwinTray) buildMenuTree(menu *Menu) (*menuBuild, error) {
	build := newMenuBuild()
	if menu == nil || len(menu.Items) == 0 {
		return build, nil
	}

	nsMenu := t.buildNSMenu("", menu, build)
	if nsMenu.IsNil() {
		return nil, errors.New("darwin: failed to build NSMenu")
	}
	build.menu = nsMenu

	// menuWillOpen:/menuDidClose: are delivered to the target.
	t.uiMu.Lock()
	target := t.target
	t.uiMu.Unlock()
	nsMenu.SendPtr(darwinSels.setDelegate, target.Ptr())

	return build, nil
}

// adoptBuildLocked makes build the newest published menu, keeping just enough
// history for clicks that AppKit has not delivered yet. A build that is
// awaiting its click is kept beyond the normal retention: with a rebuild every
// few hundred milliseconds, several menus can be published during the fade-out
// that precedes the action, and dropping the closed menu would drop the click.
// Caller must hold menuMu.
func (t *darwinTray) adoptBuildLocked(build *menuBuild) {
	kept := make([]*menuBuild, 0, menuBuildRetention+1)
	kept = append(kept, build)
	for _, old := range t.builds {
		if old == build {
			continue
		}
		if old.awaitingClick || len(kept) < menuBuildRetention {
			kept = append(kept, old)
		}
	}
	t.builds = kept
}

// currentBuildLocked returns the newest published build, or nil when no menu
// was ever set. Caller must hold menuMu.
func (t *darwinTray) currentBuildLocked() *menuBuild {
	if len(t.builds) == 0 {
		return nil
	}
	return t.builds[0]
}

// currentMenu returns the NSMenu attached to the status item, or 0 when the
// current build carries no menu.
func (t *darwinTray) currentMenu() darwin.ID {
	t.menuMu.Lock()
	defer t.menuMu.Unlock()

	build := t.currentBuildLocked()
	if build == nil {
		return 0
	}
	return build.menu
}

// attachMenu makes build the menu the status item shows. Caller must not hold
// menuMu: this calls into AppKit.
func (t *darwinTray) attachMenu(build *menuBuild) {
	t.uiMu.Lock()
	statusItem := t.statusItem
	t.uiMu.Unlock()
	if statusItem.IsNil() || build == nil {
		return
	}
	if build.menu.IsNil() {
		// [statusItem setMenu:nil] — no menu, clicks fall through to the button.
		statusItem.SendPtr(darwinSels.setMenu, 0)
		return
	}
	// [statusItem setMenu:nsMenu]
	statusItem.SendPtr(darwinSels.setMenu, build.menu.Ptr())
}

// callbackForMenu returns the callback tagged on menuH for tag, resolved in the
// build that owns the NSMenu. It returns nil when no retained build owns the
// menu or the tag.
func (t *darwinTray) callbackForMenu(menuH uintptr, tag uint32) func() {
	t.menuMu.Lock()
	defer t.menuMu.Unlock()

	build := t.buildForMenuLocked(menuH)
	if build == nil {
		return nil
	}

	return build.actions[tag]
}

// buildForMenuLocked returns the retained build that owns menuH, or nil.
// Caller must hold menuMu.
func (t *darwinTray) buildForMenuLocked(menuH uintptr) *menuBuild {
	for _, build := range t.builds {
		if _, ok := build.menus[menuH]; ok {
			return build
		}
	}

	return nil
}

// menuWillOpen records that a menu is on screen, so a rebuild arriving from
// another goroutine is queued instead of replacing the menu under the pointer.
//
// A pending build at this point means menuDidClose: was not delivered for the
// previous menu. It is applied now, otherwise a missed callback would freeze
// the menu for the rest of the process. Clicks keep working either way, because
// they resolve against the build that owns the clicked item.
func (t *darwinTray) menuWillOpen() {
	t.menuMu.Lock()
	t.menuOpen = true
	// A new menu is opening, so the action of the previous menu has been
	// delivered: the builds kept for it can be trimmed back.
	for _, build := range t.builds {
		build.awaitingClick = false
	}
	if len(t.builds) > menuBuildRetention {
		t.builds = t.builds[:menuBuildRetention]
	}
	stuck := t.pending
	t.pending = nil
	if stuck != nil {
		t.adoptBuildLocked(stuck)
	}
	t.menuMu.Unlock()

	if stuck != nil {
		t.attachMenu(stuck)
	}

	t.callbacks.InvokeMenuOpen()
}

// menuDidClose publishes a rebuild that was queued while the menu was open.
//
// AppKit sends menuDidClose: before the clicked item's action, so a build
// published here is newer than the menu the click came from. That is harmless:
// menuItemClicked: resolves the click in the build that owns the NSMenuItem,
// and the replaced build stays registered for exactly that action.
func (t *darwinTray) menuDidClose(menu darwin.ID) {
	t.menuMu.Lock()
	t.menuOpen = false
	next := t.pending
	t.pending = nil
	if next != nil {
		// The menu that was on screen can still receive the clicked item's
		// action, so keep it reachable past this publish. The delegate's sender
		// identifies it; the current build is the fallback when it is not one of
		// the retained ones.
		onScreen := t.buildForMenuLocked(menu.Ptr())
		if onScreen == nil {
			onScreen = t.currentBuildLocked()
		}
		if onScreen != nil {
			onScreen.awaitingClick = true
		}
		t.adoptBuildLocked(next)
	}
	t.menuMu.Unlock()

	if next != nil {
		t.attachMenu(next)
	}

	t.callbacks.InvokeMenuClose()
}

// buildNSMenu recursively converts a Menu into an NSMenu, filling in the build
// that describes it.
// Each actionable item is tagged with its stable MenuItem.ID() for callback
// routing, so tags are never reused for a different item across rebuilds. Every
// NSMenu handle of the tree is recorded in the build, which is what lets
// menuItemClicked: resolve the click against the menu the item belongs to.
func (t *darwinTray) buildNSMenu(title string, menu *Menu, build *menuBuild) darwin.ID {
	initDarwinSels()
	initDarwinClasses()

	// Create NSMenu.
	nsMenu := darwinClasses.NSMenu.Send(darwinSels.alloc)
	if nsMenu.IsNil() {
		return 0
	}

	if title != "" {
		nsTitle := darwin.NewNSString(title)
		nsMenu = nsMenu.SendPtr(darwinSels.initWithTitle, nsTitle.Ptr())
	} else {
		nsMenu = nsMenu.Send(darwinSels.init)
	}
	if nsMenu.IsNil() {
		return 0
	}

	// Turn off automatic menu item enabling so that the enabled state set via
	// setEnabled: (from MenuItem.Disabled / SetDisabled) is respected. With
	// autoenablesItems left at its default of YES, AppKit ignores setEnabled:
	// and enables every item whose target responds to its action, which is
	// true for all of our items.
	// [nsMenu setAutoenablesItems:NO]
	nsMenu.SendBool(darwinSels.setAutoenablesItems, false)

	build.menus[nsMenu.Ptr()] = struct{}{}

	menuClickedSel := darwin.RegisterSelector("menuItemClicked:")

	for _, item := range menu.Items {
		snapshot := item.snapshot()
		switch snapshot.itemType {
		case MenuItemSeparator:
			sep := darwinClasses.NSMenuItem.Send(darwinSels.separatorItem)
			if !sep.IsNil() {
				nsMenu.SendPtr(darwinSels.addItem, sep.Ptr())
			}

		case MenuItemSubmenu:
			// Create a placeholder NSMenuItem for the submenu.
			nsLabel := darwin.NewNSString(snapshot.label)
			emptyKey := darwin.NewNSString("")
			nsItem := darwinClasses.NSMenuItem.Send(darwinSels.alloc)
			nsItem = darwin.MsgSend3Ptr(nsItem, darwinSels.initWithTitleActionKeyEquiv,
				nsLabel.Ptr(), 0, emptyKey.Ptr())
			if nsItem.IsNil() {
				continue
			}

			// Build the submenu recursively.
			subMenu := t.buildNSMenu(snapshot.label, item.Submenu, build)
			if !subMenu.IsNil() {
				nsItem.SendPtr(darwinSels.setSubmenu, subMenu.Ptr())
			}

			// Apply the initial enabled state.
			nsItem.SendBool(darwinSels.setEnabled, !snapshot.disabled)

			// Set icon if provided.
			if len(snapshot.icon) > 0 {
				nsImage := createNSImage(snapshot.icon, false)
				if !nsImage.IsNil() {
					nsItem.SendPtr(darwinSels.setImage, nsImage.Ptr())
				}
			}

			nsMenu.SendPtr(darwinSels.addItem, nsItem.Ptr())

			// Store the submenu container handle for dynamic updates.
			// Submenu containers are NSMenuItems like any other — users can
			// call SetLabel/SetDisabled on the *MenuItem returned by
			// AddSubmenu, so it must be resolvable via build.items.
			build.items[snapshot.id] = nsItem

		default:
			// Normal or checkbox item.
			nsLabel := darwin.NewNSString(snapshot.label)
			emptyKey := darwin.NewNSString("")
			nsItem := darwinClasses.NSMenuItem.Send(darwinSels.alloc)

			// Set action to menuItemClicked: on our target.
			nsItem = darwin.MsgSend3Ptr(nsItem, darwinSels.initWithTitleActionKeyEquiv,
				nsLabel.Ptr(), uintptr(menuClickedSel), emptyKey.Ptr())
			if nsItem.IsNil() {
				continue
			}

			// Set the target so Cocoa sends the action to our GoSystrayTarget.
			t.uiMu.Lock()
			target := t.target
			t.uiMu.Unlock()
			nsItem.SendPtr(darwinSels.setTarget, target.Ptr())

			// Set tag for callback routing to the item's stable ID.
			// [nsItem setTag:snapshot.id]
			setTagSel := darwin.RegisterSelector("setTag:")
			nsItem.SendInt(setTagSel, int64(snapshot.id))

			// Set checked state for checkbox and radio items.
			// NSControlStateValueOn = 1, NSControlStateValueOff = 0
			if (snapshot.itemType == MenuItemCheckbox || snapshot.itemType == MenuItemRadio) && snapshot.checked {
				nsItem.SendInt(darwinSels.setState, 1)
			}

			// Apply the initial enabled state.
			nsItem.SendBool(darwinSels.setEnabled, !snapshot.disabled)

			// Set icon if provided.
			if len(snapshot.icon) > 0 {
				nsImage := createNSImage(snapshot.icon, false)
				if !nsImage.IsNil() {
					nsItem.SendPtr(darwinSels.setImage, nsImage.Ptr())
				}
			}

			// Register Go callback and map item ID to NSMenuItem handle for
			// UpdateItem lookup. itemWithTag: only searches the root menu, so
			// items inside submenus must be resolved via this map.
			build.actions[snapshot.id] = item.InvokeClick
			build.items[snapshot.id] = nsItem

			nsMenu.SendPtr(darwinSels.addItem, nsItem.Ptr())
		}
	}

	return nsMenu
}

// UpdateItem dispatches a menu item update to the main thread.
// AppKit requires all UI mutations on the main thread. The snapshot is
// queued on the shared ops queue and applied by the drainUpdates: pass.
func (t *darwinTray) UpdateItem(item *MenuItem) error {
	return t.updateItem(item.snapshot())
}

func (t *darwinTray) updateItem(item menuItemSnapshot) error {
	// The item can belong to the menu on screen and to a menu queued behind an
	// open popup at the same time. Both are updated: the queued menu is not on
	// screen yet, and applying the change to it now keeps it from being
	// published with the state it was built from.
	if !t.tracksItem(item.id) {
		return nil
	}

	t.runOnMain(func() {
		t.applyItemUpdate(item)
	})

	return nil
}

// tracksItem reports whether id belongs to the menu on screen or to a menu
// queued behind it. Items of older builds are gone from the UI and are left
// untouched.
func (t *darwinTray) tracksItem(id uint32) bool {
	t.menuMu.Lock()
	defer t.menuMu.Unlock()

	for _, build := range []*menuBuild{t.currentBuildLocked(), t.pending} {
		if build == nil {
			continue
		}
		if _, ok := build.items[id]; ok {
			return true
		}
	}

	return false
}

// itemHandles returns the NSMenuItem handles of the item in the menu on screen
// and in the menu queued behind it. Both are updated in place, so publishing a
// queued menu cannot undo an update that arrived while it was queued.
func (t *darwinTray) itemHandles(id uint32) []darwin.ID {
	t.menuMu.Lock()
	defer t.menuMu.Unlock()

	handles := make([]darwin.ID, 0, 2)
	for _, build := range []*menuBuild{t.currentBuildLocked(), t.pending} {
		if build == nil {
			continue
		}
		if nsItem, ok := build.items[id]; ok && !nsItem.IsNil() {
			handles = append(handles, nsItem)
		}
	}

	return handles
}

// isMainThread reports whether the calling goroutine is on the main thread,
// via +[NSThread isMainThread]. AppKit requires its calls there. BOOL is a
// signed char, returned in the low byte of the message result.
func isMainThread() bool {
	initDarwinSels()
	initDarwinClasses()
	return (darwinClasses.NSThread.Send(darwinSels.isMainThread) & 0xff) != 0
}

// runOnMain runs op on the main thread and returns once it has run or been
// dropped. A call made on the main thread itself runs op inline, unless the
// tray is already destroyed or the ops queue is closed. A call from another
// goroutine waits until op runs on the main thread — or is dropped when
// Destroy closes the queue — so a call from another goroutine before Run()
// blocks until the run loop is running (also true of updateItem). A call
// before Create, or after Destroy, is dropped. Results written inside op
// are safe to read after runOnMain returns: the op's done channel closes
// after op returns, which orders the writes for the waiting caller.
func (t *darwinTray) runOnMain(op func()) {
	if isMainThread() {
		t.uiMu.Lock()
		target := t.target
		t.uiMu.Unlock()
		if target.IsNil() || t.pendingOps.isClosed() {
			return
		}
		op()
		return
	}

	done, ok := t.postToMain(op)
	if ok {
		<-done
	}
}

// postToMain queues op for the next drainUpdates: pass on the main thread
// and returns its done channel. ok is false when the op was dropped without
// being queued: there is no click target to dispatch to (before Create), or
// the queue is already closed (after Destroy). The dispatch runs inside
// pendingOps.push under the queue lock, so close cannot run between the
// closed check and the message — and the target outlives every accepted
// dispatch, since it is released by the cleanup a later drain runs.
func (t *darwinTray) postToMain(op func()) (done <-chan struct{}, ok bool) {
	t.uiMu.Lock()
	target := t.target
	t.uiMu.Unlock()
	if target.IsNil() {
		return nil, false
	}
	return t.pendingOps.push(op, t.dispatchDrainUpdates)
}

// dispatchDrainUpdates sends drainUpdates: to the click target for the next
// main-thread pass. It runs inside pendingOps.push and pendingOps.close
// under the queue lock. The queue is closed before the target is released —
// the release is the cleanup the close schedules for a later drain — so a
// dispatch either sees a live target or a closed queue, never a released
// one.
func (t *darwinTray) dispatchDrainUpdates() {
	t.uiMu.Lock()
	target := t.target
	t.uiMu.Unlock()
	if target.IsNil() {
		return
	}
	darwin.MsgSend3Ptr(target, darwinSels.performSelectorOnMainThread,
		uintptr(darwinSels.drainUpdates), 0, 0) // waitUntilDone:NO
}

// applyPendingUpdates drains the pendingOps queue. MUST be called on the
// main thread (via the drainUpdates: ObjC callback). Every updateItem and
// runOnMain caller waits for its own queued work before returning — through
// the op's done channel — so calls from one goroutine stay ordered and a
// queued call is always applied before its caller returns. Destroy stores
// destroyOnMainThread as the queue's cleanup, which the drain runs after
// the batch, so it never blocks.
func (t *darwinTray) applyPendingUpdates() {
	t.pendingOps.drain()
}

// applyItemUpdate applies a single snapshot to the item's NSMenuItem in the
// menu on screen and, if a rebuild is queued behind it, to that one as well.
// MUST be called on the main thread.
func (t *darwinTray) applyItemUpdate(item menuItemSnapshot) {
	handles := t.itemHandles(item.id)
	if len(handles) == 0 {
		return
	}

	nsTitle := darwin.NewNSString(item.label)
	var nsImage darwin.ID
	if len(item.icon) > 0 {
		nsImage = createNSImage(item.icon, false)
	}

	for _, nsItem := range handles {
		if !nsTitle.IsNil() {
			nsItem.SendPtr(darwinSels.setTitle, nsTitle.Ptr())
		}

		if item.itemType == MenuItemCheckbox || item.itemType == MenuItemRadio {
			state := int64(0)
			if item.checked {
				state = 1
			}
			nsItem.SendInt(darwinSels.setState, state)
		}

		nsItem.SendBool(darwinSels.setEnabled, !item.disabled)

		if !nsImage.IsNil() {
			nsItem.SendPtr(darwinSels.setImage, nsImage.Ptr())
		}
	}
}

// ShowNotification displays an OS-level notification using NSUserNotification.
// NSUserNotification was deprecated in macOS 10.14 in favor of UNUserNotification,
// but remains functional through at least macOS 14. A future version may migrate
// to UNUserNotificationCenter.
//
// The AppKit work runs on the main thread through runOnMain. A call from a
// non-main goroutine before Create has no target to dispatch to and is
// dropped, returning nil; the same applies after Destroy.
func (t *darwinTray) ShowNotification(title, message string) error {
	var ret error
	t.runOnMain(func() {
		initDarwinSels()
		initDarwinClasses()

		// Create NSUserNotification.
		notification := darwinClasses.NSUserNotification.Send(darwinSels.alloc)
		notification = notification.Send(darwinSels.init)
		if notification.IsNil() {
			ret = errors.New("darwin: failed to create NSUserNotification")
			return
		}

		// Set title.
		nsTitle := darwin.NewNSString(title)
		if !nsTitle.IsNil() {
			notification.SendPtr(darwinSels.setTitle, nsTitle.Ptr())
		}

		// Set informative text (body).
		nsMessage := darwin.NewNSString(message)
		if !nsMessage.IsNil() {
			notification.SendPtr(darwinSels.setInformativeText, nsMessage.Ptr())
		}

		// Deliver via the default notification center.
		center := darwinClasses.NSUserNotificationCenter.Send(darwinSels.defaultUserNotificationCenter)
		if center.IsNil() {
			ret = errors.New("darwin: failed to get NSUserNotificationCenter")
			return
		}

		center.SendPtr(darwinSels.deliverNotification, notification.Ptr())
	})

	return ret
}

// Show makes the tray icon visible. The status item is visible immediately
// after Create(), so this is effectively a no-op unless Hide() was called.
func (t *darwinTray) Show() error {
	t.uiMu.Lock()
	statusItem := t.statusItem
	t.uiMu.Unlock()
	if !statusItem.IsNil() {
		// Already visible.
		return nil
	}

	// Re-create the status item if it was removed by Hide().
	if t.statusBar.IsNil() {
		return errors.New("darwin: tray not created")
	}

	var ret error
	t.runOnMain(func() {
		t.uiMu.Lock()
		statusItem := t.statusItem
		t.uiMu.Unlock()
		if !statusItem.IsNil() {
			return // became visible while the op was queued
		}
		if t.statusBar.IsNil() {
			ret = errors.New("darwin: tray not created")
			return
		}

		newItem := t.statusBar.SendDouble(darwinSels.statusItemWithLen, nsVariableStatusItemLength)
		if newItem.IsNil() {
			ret = errors.New("darwin: failed to re-create NSStatusItem")
			return
		}
		btn := newItem.Send(darwinSels.button)

		t.uiMu.Lock()
		t.statusItem = newItem
		t.btn = btn
		hasIcon := len(t.iconData) > 0
		hasDarkIcon := len(t.iconDark) > 0
		t.uiMu.Unlock()

		// Resume observing the new button's appearance if a dark icon is set.
		t.setObservingAppearanceOnMain(hasDarkIcon)

		// Restore icon if we had one, preserving its template/dark variants.
		if hasIcon {
			if err := t.applyIconOnMain(); err != nil {
				slog.Warn("darwin: failed to restore icon after Show", "err", err)
			}
		}

		// Restore menu if we had one.
		if nsMenu := t.currentMenu(); !nsMenu.IsNil() {
			newItem.SendPtr(darwinSels.setMenu, nsMenu.Ptr())
		}

		// Restore target/action for click handling.
		t.uiMu.Lock()
		target := t.target
		t.uiMu.Unlock()
		if !target.IsNil() && !btn.IsNil() {
			btn.SendPtr(darwinSels.setTarget, target.Ptr())
			trayClickedSel := darwin.RegisterSelector("trayClicked:")
			btn.SendPtr(darwinSels.setAction, uintptr(trayClickedSel))
		}
	})

	return ret
}

// Hide removes the status item from the menu bar without destroying the tray.
// Call Show() to make it visible again.
func (t *darwinTray) Hide() error {
	t.uiMu.Lock()
	statusItem := t.statusItem
	t.uiMu.Unlock()
	if t.statusBar.IsNil() || statusItem.IsNil() {
		return nil
	}

	t.runOnMain(func() {
		t.uiMu.Lock()
		statusItem := t.statusItem
		t.uiMu.Unlock()
		if t.statusBar.IsNil() || statusItem.IsNil() {
			return // already hidden
		}

		// The button is released with the status item, so stop observing it first.
		t.setObservingAppearanceOnMain(false)

		// [statusBar removeStatusItem:statusItem]
		t.statusBar.SendPtr(darwinSels.removeStatusItem, statusItem.Ptr())

		t.uiMu.Lock()
		t.statusItem = 0
		t.btn = 0
		t.uiMu.Unlock()
	})

	return nil
}

// Bounds returns the tray icon's screen position.
// On macOS, NSStatusItem does not provide a direct API for this.
// Returns zeros; callers should not depend on this for positioning.
func (t *darwinTray) Bounds() (int, int, int, int) {
	// NSStatusItem window frame could be queried via [[[statusItem button] window] frame],
	// but this requires NSRect return handling. For v1, return zeros.
	return 0, 0, 0, 0
}

// Run blocks the calling goroutine, running the Cocoa event loop ([NSApp run]).
// It returns when the loop is stopped after the last tray's Destroy() has run.
// Only call Run() once per process: the shared NSApplication event loop serves
// all tray icons.
func (t *darwinTray) Run() error {
	initDarwinSels()
	initDarwinClasses()

	// Get or create the shared NSApplication.
	nsApp := darwinClasses.NSApplication.Send(darwinSels.sharedApplication)
	if nsApp.IsNil() {
		return errors.New("darwin: failed to get NSApplication")
	}
	trayRegistryMu.Lock()
	runningNSApp = nsApp
	trayRegistryMu.Unlock()

	// Set activation policy to accessory (no dock icon for tray-only apps).
	nsApp.SendInt(darwinSels.setActivationPolicy, nsApplicationActivationPolicyAccessory)

	// Finish launching is required before the event loop can process events.
	nsApp.Send(darwinSels.finishLaunching)

	// Run the Cocoa event loop. This blocks until [NSApp stop:] is sent and
	// the wake event posted by Destroy() is processed.
	// [NSApp run]
	nsApp.Send(darwinSels.run)

	trayRegistryMu.Lock()
	if runningNSApp == nsApp {
		runningNSApp = 0
	}
	trayRegistryMu.Unlock()

	return nil
}

// Destroy releases all resources associated with the tray icon.
// Safe to call from any goroutine, and never blocks the caller. The ops
// queue is closed before Destroy returns: setters, Hide,
// ShowNotification and item updates called afterwards are dropped, and
// callers already waiting on queued ops are released. The AppKit cleanup
// is still deferred to the main thread — scheduled once through the
// queue's cleanup slot, dispatched under the queue lock with
// waitUntilDone:NO, and never waited on — even when Destroy itself runs on
// the main thread. It is idempotent: only the first close schedules the
// cleanup. The AppKit cleanup and the event-loop stop are executed on the
// main thread (drainUpdates:), so the ordering is deterministic:
//
//	final cleanup → [NSApp stop:] → wake event → [NSApp run] returns → Run() returns
//
// While the loop is running, the drain is serviced before the wake event it
// posts, so cleanup always completes before Run() returns. With no run loop
// — before Run or after it exited — the cleanup runs the next time the loop
// drains; if the loop has already exited for good it never runs, but the
// tray work is still rejected. Like the setters, a call before Create is a
// no-op.
func (t *darwinTray) Destroy() {
	t.uiMu.Lock()
	target := t.target
	t.uiMu.Unlock()
	if target.IsNil() {
		return
	}
	t.pendingOps.close(t.destroyOnMainThread, t.dispatchDrainUpdates)
}

// destroyOnMainThread performs the actual AppKit cleanup.
// MUST be called on the main thread. Destroy closed the ops queue before
// scheduling this as the drain's cleanup, so nothing queued can run after
// the release below; the drain runs this after dropping the rest of the
// batch.
func (t *darwinTray) destroyOnMainThread() {
	// Stop observing the button before it and the target are released.
	t.setObservingAppearanceOnMain(false)

	// Remove the status item from the menu bar.
	t.uiMu.Lock()
	statusItem := t.statusItem
	t.uiMu.Unlock()
	if !t.statusBar.IsNil() && !statusItem.IsNil() {
		t.statusBar.SendPtr(darwinSels.removeStatusItem, statusItem.Ptr())
	}

	// Unregister from tray registry before releasing the target. Only the final
	// tray owns shutdown of the shared application event loop.
	lastTray := false
	var nsApp darwin.ID
	t.uiMu.Lock()
	target := t.target
	t.uiMu.Unlock()
	if !target.IsNil() {
		trayRegistryMu.Lock()
		delete(trayRegistryMap, target.Ptr())
		lastTray = shouldStopDarwinApplication(len(trayRegistryMap))
		nsApp = runningNSApp
		trayRegistryMu.Unlock()
	}

	// Detach the menu delegate before the target is released: NSMenu.delegate is
	// an unretained reference, and a menu that outlives the target would call
	// back into a freed object.
	t.menuMu.Lock()
	builds := t.builds
	t.builds = nil
	t.pending = nil
	t.menuOpen = false
	t.menuMu.Unlock()
	for _, build := range builds {
		if build.menu.IsNil() {
			continue
		}
		build.menu.SendPtr(darwinSels.setDelegate, 0)
	}

	// Release ObjC objects.
	t.uiMu.Lock()
	if !t.target.IsNil() {
		t.target.Send(darwinSels.release)
		t.target = 0
	}
	t.statusItem = 0
	t.btn = 0
	t.uiMu.Unlock()

	// Stop the shared application and wake its event loop with a real event.
	// [NSApp run] only re-checks the stop flag after processing an event; a
	// bare CFRunLoopStop wake is insufficient (verified on macOS 14-26).
	// stop: is thread-safe, and postEvent:atStart:YES delivers the wake event
	// at the head of the queue (gogpu reference pattern).
	if lastTray && !nsApp.IsNil() {
		nsApp.SendPtr(darwinSels.stop, 0)
		darwin.PostAppDefinedEvent(nsApp)
	}
}

func shouldStopDarwinApplication(remainingTrays int) bool {
	return remainingTrays == 0
}
