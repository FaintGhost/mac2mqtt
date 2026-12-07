package main

import (
	"bytes"
	"context"

	"image/png"
	"log"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/config"
	"mac2mqtt/internal/discover"
	"mac2mqtt/internal/homeassistant"
	"mac2mqtt/internal/service"
	"mac2mqtt/internal/system"
	"mac2mqtt/locales"
)

const fallbackVersion = "0.1.0"

type app struct {
	version string

	cfgPath string
	// cfg is the configuration in effect; draft, the settings as Settings
	// edits them.
	cfg   *ui.Signal[config.Config]
	draft settingsDraft

	win  *mygo.Window
	tray *mygo.Tray
	// openTrayMenu is retained only while the popup is tracking. Its items
	// update in place so the status follows MQTT while the menu is open.
	openTrayMenu *mygo.Menu
	tab          *ui.Signal[int]
	latest       *ui.Signal[system.Snapshot]

	mqttStatus    *ui.Signal[service.Status]
	settingsError *ui.Signal[string]
	// editing is whether a field of Settings has the focus: its changes
	// save once it loses it. tried is the last draft saving refused, not
	// tried again until it changes.
	editing     *ui.Signal[bool]
	tried       *config.Config
	configError string
	quitting    atomic.Bool

	// publishing mirrors the published entity groups, in entityGroups'
	// order, for the switches that turn them on and off.
	publishing []*ui.Signal[bool]
	// skipMedia is true while Now Playing is not published, so that
	// snapshots, on the service's goroutine, do not read it.
	skipMedia atomic.Bool

	openAtLogin        *ui.Signal[bool]
	loginNeedsApproval *ui.Signal[bool]
	loginError         *ui.Signal[string]
	trayPhase          service.Phase
	// menuIcons are the tray menu's icons, made once per glyph or color.
	menuIcons map[any]*mygo.MenuIcon

	// appIcons are the icons of the apps that played, as the Now Playing
	// card shows them; a nil entry is one being fetched or missing.
	appIcons *ui.Signal[map[string]*ui.Bitmap]

	// The first setup: the brokers found on the network, and the last
	// test of the connection's settings.
	found      *ui.Signal[[]discover.Broker]
	searching  *ui.Signal[bool]
	testing    *ui.Signal[bool]
	testResult *ui.Signal[string]
	testFailed *ui.Signal[bool]

	// Remote unlocking: whether the Keychain has what it needs, and what
	// Settings is typing in.
	unlocker          *unlocker
	unlockHasPassword *ui.Signal[bool]
	unlockHasPIN      *ui.Signal[bool]
	unlockPassword    *ui.Signal[string]
	unlockPIN         *ui.Signal[string]
	unlockSaving      *ui.Signal[bool]
	unlockNote        *ui.Signal[string]
	unlockFailed      *ui.Signal[bool]
	// The last time Home Assistant asked to unlock, and how it went.
	unlockLast *ui.Signal[unlockAttempt]

	uiMu       sync.Mutex
	uiQueue    []func()
	uiRunning  bool
	copiedYAML *ui.Signal[bool]

	// The updater's preferences, as the Settings switches show them.
	autoUpdateChecks    *ui.Signal[bool]
	autoUpdateDownloads *ui.Signal[bool]
	lastUpdateCheck     *ui.Signal[time.Time]
	availableUpdate     *ui.Signal[string]

	collector  *system.Collector
	controller *system.Controller

	runtimeOnline    atomic.Bool
	runtimeMetered   atomic.Bool
	runtimeOnBattery atomic.Bool
	runtimeIdleNanos atomic.Int64
	runtimeCancel    context.CancelFunc

	svcMu  sync.Mutex
	svcGen uint64
	svc    *service.Manager
	svcRun *serviceRun
}

type serviceRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func newApp() *app {
	v := mygo.App.Version()
	if v == "" {
		v = fallbackVersion
	}
	a := &app{
		version: v,
		// Whole values a write replaces, whatever it changed: what reads
		// them derives what it shows, and changes only as that does.
		cfg:     ui.NewSignalFunc(config.Default(), nil),
		latest:  ui.NewSignalFunc(system.Snapshot{}, nil),
		draft:   newSettingsDraft(),
		editing: ui.NewSignal(false),

		tab:                 ui.NewSignal(tabOverview),
		mqttStatus:          ui.NewSignal(service.Status{}),
		settingsError:       ui.NewSignal(""),
		openAtLogin:         ui.NewSignal(false),
		loginNeedsApproval:  ui.NewSignal(false),
		loginError:          ui.NewSignal(""),
		appIcons:            ui.NewSignalFunc(map[string]*ui.Bitmap{}, nil),
		found:               ui.NewSignalFunc([]discover.Broker(nil), nil),
		searching:           ui.NewSignal(false),
		testing:             ui.NewSignal(false),
		testResult:          ui.NewSignal(""),
		testFailed:          ui.NewSignal(false),
		unlockHasPassword:   ui.NewSignal(false),
		unlockHasPIN:        ui.NewSignal(false),
		unlockPassword:      ui.NewSignal(""),
		unlockPIN:           ui.NewSignal(""),
		unlockSaving:        ui.NewSignal(false),
		unlockNote:          ui.NewSignal(""),
		unlockFailed:        ui.NewSignal(false),
		unlockLast:          ui.NewSignal(unlockAttempt{}),
		copiedYAML:          ui.NewSignal(false),
		autoUpdateChecks:    ui.NewSignal(false),
		autoUpdateDownloads: ui.NewSignal(false),
		lastUpdateCheck:     ui.NewSignal(time.Time{}),
		availableUpdate:     ui.NewSignal(""),
	}
	a.publishing = make([]*ui.Signal[bool], len(entityGroups))
	for i := range a.publishing {
		a.publishing[i] = ui.NewSignal(false)
	}
	return a
}

// editConfig changes the configuration in effect, as fn edits it.
func (a *app) editConfig(fn func(c *config.Config)) {
	cfg := a.cfg.Peek()
	fn(&cfg)
	a.cfg.Set(cfg)
}

func (a *app) ready() {
	userData, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		log.Printf("Mac2MQTT: user data directory: %v", err)
		userData = "."
	}
	a.cfgPath = filepath.Join(userData, "config.json")

	cfg, exists, loadErr := config.Load(a.cfgPath)
	a.applyConfig(cfg)
	// The app's language follows the system unless the user chose one.
	mygo.App.SetLocale(a.cfg.Peek().UI.Language)

	if loadErr != nil {
		a.configError = loadErr.Error()
		a.settingsError.Set(locales.ErrorReadConfig(a.cfgPath, loadErr.Error()))
	} else if a.cfg.Peek().Broker.Host == "" {
		a.configError = locales.ErrorNotConfigured()
		a.settingsError.Set(locales.ErrorEnterHost())
	}
	a.collector = system.NewCollector(a.version)
	a.controller = system.NewController()
	a.unlocker = &unlocker{secrets: mygo.Secrets, unlock: a.controller.UnlockScreen, now: time.Now}
	a.loadUnlock()

	a.readOpenAtLogin()
	a.readUpdatePrefs()
	updater.OnChange(func() { a.ui(a.readUpdatePrefs) })
	a.createTray()
	a.updateTray()
	a.installMenu()
	a.registerLifecycle()
	mygo.App.OnLocaleChanged(func(string) {
		if a.win != nil {
			a.win.SetTitle(locales.AppName())
		}
		a.installMenu()
		a.updateTray()
		// Home Assistant shows the entities' names in the new language.
		a.restartService()
	})

	// The window opens on the first run, to set up: on Overview's welcome,
	// which leads to the broker's settings; on Settings when the
	// configuration could not be read, which says why. Otherwise the app
	// starts in the menu bar, with no window to keep in memory.
	if exists == false || a.cfg.Peek().Broker.Host == "" || loadErr != nil {
		a.tab.Set(tabOverview)
		if loadErr != nil {
			a.tab.Set(tabSettings)
		}
		a.showWindow()
		if a.cfg.Peek().Broker.Host == "" {
			a.findBrokers()
		}
	}
	a.captureRuntime()
	a.startRuntimePoller()
	a.refreshSnapshot()
	a.restartService()
}

func (a *app) applyConfig(cfg config.Config) {
	cfg.Normalize()
	a.cfg.Set(cfg)
	a.draft.load(cfg)
	for i, g := range entityGroups {
		a.publishing[i].Set(cfg.HomeAssistant.Publishes(g.id))
	}
	a.skipMedia.Store(!cfg.HomeAssistant.Publishes(homeassistant.GroupMedia))
}

// saveConfig saves the settings in effect, for those that apply at once.
func (a *app) saveConfig() {
	if a.cfgPath == "" {
		return
	}
	if err := a.cfg.Peek().Save(a.cfgPath); err != nil {
		a.settingsError.Set(err.Error())
	}
}

// setPublishes publishes an entity group or stops publishing it, at once:
// the service reconnects, publishing the discovery of what is on and
// clearing that of what is off.
func (a *app) setPublishes(group string, on bool) {
	a.editConfig(func(c *config.Config) { c.HomeAssistant.SetPublishes(group, on) })
	cfg := a.cfg.Peek()
	for i, g := range entityGroups {
		a.publishing[i].Set(cfg.HomeAssistant.Publishes(g.id))
	}
	a.skipMedia.Store(!cfg.HomeAssistant.Publishes(homeassistant.GroupMedia))
	if cfg.Validate() == nil {
		a.saveConfig()
	}
	a.refreshSnapshot()
	a.restartService()
}

// setOpenAtLogin makes the app a login item, or stops it being one. On
// macOS 13 and later the user may have to allow it in System Settings,
// which MyGo reports as an error naming Login Items.
func (a *app) setOpenAtLogin(open bool) {
	err := mygo.App.SetOpenAtLogin(open)
	approval := open && err != nil && strings.Contains(err.Error(), "Login Items")
	a.loginNeedsApproval.Set(approval)
	a.loginError.Set("")
	if err != nil && !approval {
		a.loginError.Set(locales.ErrorOpenAtLogin(err.Error()))
	}
	a.openAtLogin.Set(mygo.App.OpenAtLogin() || approval)
	a.updateOpenTrayMenu()
}

// readOpenAtLogin reads whether the app opens at login, as the user may
// allow or remove it in System Settings while the app runs.
func (a *app) readOpenAtLogin() {
	if mygo.App.OpenAtLogin() {
		a.openAtLogin.Set(true)
		a.loginNeedsApproval.Set(false)
	} else if !a.loginNeedsApproval.Peek() {
		a.openAtLogin.Set(false)
	}
}

func (a *app) createWindow() {
	a.win = mygo.NewWindow(mygo.WindowOptions{
		Title:         locales.AppName(),
		Width:         820,
		Height:        660,
		MinWidth:      720,
		MinHeight:     520,
		StateKey:      "main-v3",
		TitleBarStyle: mygo.TitleBarHidden,
		// Inside the sidebar's glass, clear of its rounded corner, as
		// macOS 26 places them in a window with a floating sidebar.
		TrafficLightPosition: &mygo.Point{X: sidebarInset + 12, Y: sidebarInset + 12},
		DisableMinimize:      false,
		DisableFullScreen:    true,
		Content:              ui.View(a.view),
	})
	// Closing the window lets it go, with what it holds on the GPU, which
	// is most of the app's memory: opening it again makes a new one.
	win := a.win
	win.OnClosed(func() {
		if a.win == win {
			a.win = nil
		}
		// A field being edited saves as the window goes, with its view.
		a.editing.Set(false)
		a.autosave()
	})
}

// ui runs fn on the main thread, where the app's state and its signals
// live, as the window's handlers run if one is open. It returns at once, and runs fns in the order
// they came: the MQTT service reports its status through it, and must not
// wait for the main thread, which may be waiting for it to stop.
func (a *app) ui(fn func()) {
	a.uiMu.Lock()
	a.uiQueue = append(a.uiQueue, fn)
	start := !a.uiRunning
	a.uiRunning = true
	a.uiMu.Unlock()
	if start {
		go a.runUI()
	}
}

func (a *app) runUI() {
	for {
		a.uiMu.Lock()
		if len(a.uiQueue) == 0 {
			a.uiRunning = false
			a.uiMu.Unlock()
			return
		}
		fns := a.uiQueue
		a.uiQueue = nil
		a.uiMu.Unlock()
		run := func() {
			for _, fn := range fns {
				fn()
			}
		}
		mygo.RunOnMain(func() {
			// Through the window, when one is open, as its handlers run:
			// the signals they set wake what shows them once, together.
			if a.win != nil {
				a.win.Update(run)
			} else {
				run()
			}
		})
	}
}

func (a *app) createTray() {
	var err error
	a.tray, err = mygo.NewTray(mygo.TrayOptions{
		ID:             "mac2mqtt",
		Icon:           trayIcon(false),
		IconIsTemplate: true,
		ToolTip:        locales.AppName(),
	})
	if err != nil {
		log.Printf("Mac2MQTT: tray: %v", err)
		return
	}
	// Either click opens the menu, as a menu bar extra's does; the menu is
	// built as it opens, so it shows the current state.
	popUp := func() {
		a.openTrayMenu = a.trayMenu()
		a.tray.SetMenu(a.openTrayMenu)
		defer func() {
			a.openTrayMenu = nil
			a.tray.SetMenu(nil)
		}()
		a.tray.PopUpMenu()
	}
	a.tray.OnClick(popUp)
	a.tray.OnRightClick(popUp)
}

func (a *app) trayMenu() *mygo.Menu {
	st := a.status()
	cfg := a.cfg.Peek()
	configured := strings.TrimSpace(cfg.Broker.Host) != ""
	// The status and what plays read as items, not grayed out, and open
	// the window, where they show in full.
	open := func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }
	// Each reads on two lines: the state, and what it is of.
	broker := ""
	if configured {
		broker = cfg.BrokerAddress()
	}
	items := []*mygo.MenuItem{{ID: "status", Label: st.label, Subtitle: broker, Icon: a.statusDot(st.color), Click: open}}
	if m := a.latest.Peek().Media; m != nil {
		items = append(items, &mygo.MenuItem{Label: truncate(m.Title, 40), Subtitle: truncate(m.Artist, 40), Icon: a.menuIcon(iconMusic), Click: open})
	}
	// Every item has an icon, so that the labels line up in one column.
	update := updater.MenuItem()
	update.Icon = a.menuIcon(iconUpdate)
	if v := updater.AvailableVersion(); v != "" {
		update.Label = locales.MenuUpdateTo(v)
	}
	pause, pauseGlyph := locales.MenuPauseReporting(), iconPause
	if !cfg.Reporting.Enabled {
		pause, pauseGlyph = locales.MenuResumeReporting(), iconPlay
	}
	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{Label: locales.MenuOpenApp(), Icon: a.menuIcon(iconOverview), Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }},
		&mygo.MenuItem{ID: "publish", Label: locales.MenuPublishNow(), Icon: a.menuIcon(iconSend), Disabled: st.phase != service.PhaseOnline, Click: func(*mygo.MenuItem, *mygo.Window) { a.publishNow() }},
		&mygo.MenuItem{ID: "reconnect", Label: locales.MenuReconnect(), Icon: a.menuIcon(iconRefresh), Disabled: !configured || !cfg.Reporting.Enabled, Click: func(*mygo.MenuItem, *mygo.Window) { a.restartService() }},
		&mygo.MenuItem{ID: "reporting", Label: pause, Icon: a.menuIcon(pauseGlyph), Disabled: !configured, Click: func(*mygo.MenuItem, *mygo.Window) { a.setReporting(!a.cfg.Peek().Reporting.Enabled) }},
		mygo.Separator(),
		&mygo.MenuItem{ID: "login", Label: locales.OpenAtLoginLabel(), Type: mygo.MenuItemCheckbox, Checked: a.openAtLogin.Peek(), Icon: a.menuIcon(iconLogin), Click: func(item *mygo.MenuItem, _ *mygo.Window) {
			a.setOpenAtLogin(item.Checked)
			if a.loginNeedsApproval.Peek() {
				openLoginItems()
			}
		}},
		&mygo.MenuItem{Label: locales.MenuSettings(), Icon: a.menuIcon(iconSettings), Click: func(*mygo.MenuItem, *mygo.Window) { a.showSettings() }},
		update,
		mygo.Separator(),
		&mygo.MenuItem{Role: mygo.RoleQuit, Label: locales.QuitApp(), Icon: a.menuIcon(iconQuit)},
	)
	return mygo.NewMenu(items)
}

// updateOpenTrayMenu keeps a visible menu consistent with configuration and
// asynchronous MQTT status changes without replacing the menu under the user.
func (a *app) updateOpenTrayMenu() {
	menu := a.openTrayMenu
	if menu == nil {
		return
	}
	st := a.status()
	cfg := a.cfg.Peek()
	configured := strings.TrimSpace(cfg.Broker.Host) != ""
	broker := ""
	if configured {
		broker = cfg.BrokerAddress()
	}
	status := menu.ItemByID("status")
	status.SetLabel(st.label)
	status.SetIcon(a.statusDot(st.color))
	status.SetSubtitle(broker)
	menu.ItemByID("publish").SetEnabled(st.phase == service.PhaseOnline)
	menu.ItemByID("reconnect").SetEnabled(configured && cfg.Reporting.Enabled)
	reporting := menu.ItemByID("reporting")
	reporting.SetEnabled(configured)
	if cfg.Reporting.Enabled {
		reporting.SetLabel(locales.MenuPauseReporting())
		reporting.SetIcon(a.menuIcon(iconPause))
	} else {
		reporting.SetLabel(locales.MenuResumeReporting())
		reporting.SetIcon(a.menuIcon(iconPlay))
	}
	menu.ItemByID("login").SetChecked(a.openAtLogin.Peek())
}

// setReporting pauses or resumes reporting from the tray, saving it.
func (a *app) setReporting(on bool) {
	defer a.updateTray()
	next := a.cfg.Peek()
	next.Reporting.Enabled = on
	if next.Validate() != nil {
		return
	}
	a.cfg.Set(next)
	a.draft.reporting.Set(on)
	a.saveConfig()
	a.restartService()
}

// updateTray shows in the menu bar whether reports reach the broker: the
// icon dims while they do not.
func (a *app) updateTray() {
	a.updateOpenTrayMenu()
	if a.tray == nil {
		return
	}
	st := a.status()
	if st.phase != a.trayPhase {
		a.trayPhase = st.phase
		_ = a.tray.SetIcon(trayIcon(st.phase != service.PhaseOnline), true)
	}
	a.tray.SetToolTip(locales.AppName() + " — " + st.label)
}

// menuIcon draws glyph as the icon of a tray menu item, as macOS 26 shows
// symbols beside its menus' items: 16 points at 3×, in black, which macOS
// tints as the menu's text (a template image).
func (a *app) menuIcon(glyph *ui.SVG) *mygo.MenuIcon {
	return a.cachedMenuIcon(glyph, true, func() {
		ui.Icon(glyph).Style(s.FontSize(14), s.TextColor(s.RGB(0, 0, 0)))
	})
}

// statusDot draws the status's dot, in its color, as the sidebar shows it.
func (a *app) statusDot(color s.Color) *mygo.MenuIcon {
	return a.cachedMenuIcon(color, false, func() {
		ui.Box().Style(dot(8), s.Background(color))
	})
}

func (a *app) cachedMenuIcon(key any, template bool, draw func()) *mygo.MenuIcon {
	if icon, ok := a.menuIcons[key]; ok {
		return icon
	}
	img := ui.Render(func() {
		ui.Current().Root().Style(s.Background(s.Transparent))
		ui.Box().Style(fill, centered).Children(draw)
	}, 16, 16, 3)
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	icon, err := mygo.NewMenuIcon(b.Bytes(), template)
	if err != nil {
		log.Printf("Mac2MQTT: menu icon: %v", err)
	}
	if a.menuIcons == nil {
		a.menuIcons = map[any]*mygo.MenuIcon{}
	}
	a.menuIcons[key] = icon
	return icon
}

// truncate shortens s to n columns, as a menu shows them: wide characters,
// as Chinese or Japanese ones, take two.
func truncate(s string, n int) string {
	w := 0
	for i, r := range s {
		w += runeWidth(r)
		if w > n {
			// Leave a column for the ellipsis.
			cut, cw := s[:i], w-runeWidth(r)
			for cw > n-1 {
				last, size := utf8.DecodeLastRuneInString(cut)
				cut, cw = cut[:len(cut)-size], cw-runeWidth(last)
			}
			return cut + "…"
		}
	}
	return s
}

// runeWidth is how many columns r takes: two for East Asian wide and
// fullwidth characters, one for the rest.
func runeWidth(r rune) int {
	if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hangul, r) ||
		unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) ||
		(r >= 0x3000 && r <= 0x303f) || (r >= 0xff00 && r <= 0xff60) || (r >= 0xffe0 && r <= 0xffe6) {
		return 2
	}
	return 1
}

func (a *app) installMenu() {
	mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{Role: mygo.RoleEditMenu},
		{Label: locales.AppName(), Submenu: []*mygo.MenuItem{
			{Label: locales.MenuShowWindow(), Accelerator: "CmdOrCtrl+Shift+M", Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }},
			{Label: locales.MenuPublishNow(), Accelerator: "CmdOrCtrl+Shift+P", Click: func(*mygo.MenuItem, *mygo.Window) { a.publishNow() }},
			{Label: locales.MenuReconnect(), Click: func(*mygo.MenuItem, *mygo.Window) { a.restartService() }},
			mygo.Separator(),
			{Label: locales.MenuSettings(), Accelerator: "CmdOrCtrl+,", Click: func(*mygo.MenuItem, *mygo.Window) { a.showSettings() }},
			updater.MenuItem(),
		}},
		{Role: mygo.RoleWindowMenu},
	}))
}

func (a *app) registerLifecycle() {
	mygo.Power.OnLockScreen(func() {
		a.collector.SetLocked(true)
		a.captureRuntime()
		a.refreshSnapshot()
		a.publishNow()
	})
	mygo.Power.OnUnlockScreen(func() {
		a.collector.SetLocked(false)
		a.captureRuntime()
		a.refreshSnapshot()
		a.publishNow()
	})
	// Going to sleep, the Mac says so at once, rather than leaving Home
	// Assistant to notice once the broker gives up on it; macOS waits for
	// this before it sleeps. The state published next, as it wakes or as
	// the next report comes, says it is back.
	mygo.Power.OnSuspend(func() {
		a.svcMu.Lock()
		svc := a.svc
		a.svcMu.Unlock()
		if svc != nil {
			svc.Suspend(2 * time.Second)
		}
	})
	// Waking and a network coming back reconnect at once, rather than
	// after the backoff the dropped connection was waiting out.
	mygo.Power.OnResume(func() {
		a.captureRuntime()
		a.refreshSnapshot()
		a.retryNow()
		a.publishNow()
	})
	mygo.Network.OnChanged(func(mygo.NetworkStatus) {
		a.captureRuntime()
		a.refreshSnapshot()
		a.retryNow()
		a.publishNow()
	})
}

func (a *app) showWindow() {
	if a.win == nil {
		a.createWindow()
	}
	if a.win.IsMinimized() {
		a.win.Restore()
	}
	a.readOpenAtLogin()
	a.win.Show()
	a.win.Focus()
}

func (a *app) showSettings() {
	a.tab.Set(tabSettings)
	a.showWindow()
}

func (a *app) toggleWindow() {
	if a.win == nil {
		return
	}
	if a.win.IsVisible() {
		a.win.Close()
	} else {
		a.showWindow()
	}
}

// readUpdatePrefs reads the updater's preferences for the Settings page.
func (a *app) readUpdatePrefs() {
	a.autoUpdateChecks.Set(updater.AutomaticChecks())
	a.autoUpdateDownloads.Set(updater.AutomaticDownloads())
	a.lastUpdateCheck.Set(updater.LastCheck())
	a.availableUpdate.Set(updater.AvailableVersion())
}

// notify shows a notification from Home Assistant.
func notify(_ context.Context, title, message string) error {
	return mygo.NewNotification(mygo.NotificationOptions{
		Title: displayOr(title, "Home Assistant"),
		Body:  message,
	}).Show()
}

// mediaControl sends a command to the Now Playing app from the window,
// then shows and publishes what plays once it has changed.
func (a *app) mediaControl(command system.MediaCommand) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := a.controller.SendMediaCommand(ctx, command); err != nil {
			log.Printf("Mac2MQTT: %v", err)
			return
		}
		time.Sleep(300 * time.Millisecond)
		a.refreshSnapshot()
		a.publishNow()
	}()
}

func (a *app) retryNow() {
	a.svcMu.Lock()
	svc := a.svc
	a.svcMu.Unlock()
	if svc != nil {
		svc.Retry()
	}
}

func (a *app) publishNow() {
	a.svcMu.Lock()
	svc := a.svc
	a.svcMu.Unlock()
	if svc != nil {
		svc.PublishNow()
	}
}

func (a *app) restartService() {
	a.restartServiceWithCleanup(nil)
}

func (a *app) restartServiceWithCleanup(cleanup []string) {
	cfg := a.cfg.Peek()
	go a.restartServiceNow(cfg, cleanup)
}

func (a *app) restartServiceNow(cfg config.Config, cleanup []string) {
	a.svcMu.Lock()
	a.svcGen++
	gen := a.svcGen
	old := a.svcRun
	a.svcRun = nil
	a.svc = nil
	a.svcMu.Unlock()

	if old != nil {
		old.cancel()
		<-old.done
	}
	if a.quitting.Load() || cfg.Reporting.Enabled == false || strings.TrimSpace(cfg.Broker.Host) == "" {
		if a.quitting.Load() == false {
			a.setStatus(service.Status{Phase: service.PhaseIdle, Broker: cfg.BrokerAddress()})
		}
		return
	}

	// Home Assistant gets a lock that unlocks once the Keychain has the
	// login password, and the PIN unless it unlocks without.
	var unlockScreen func(context.Context, string) error
	withoutPIN := cfg.HomeAssistant.UnlockWithoutPIN
	if cfg.HomeAssistant.RemoteUnlock && a.unlocker.ready(withoutPIN) {
		unlockScreen = func(ctx context.Context, code string) error {
			err := a.unlocker.Unlock(ctx, code, withoutPIN)
			a.unlockAttempted(err)
			return err
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	run := &serviceRun{cancel: cancel, done: make(chan struct{})}
	mgr := service.New(service.Options{
		Config:        cfg,
		Version:       a.version,
		CleanupTopics: cleanup,
		EntityNames:   entityNames(),
		Snapshot:      a.snapshot,
		OnStatus:      a.setStatus,
		OnState: func(s system.Snapshot) {
			a.ui(func() { a.latest.Set(s) })
		},
		SetVolume: func(ctx context.Context, volume int) error {
			return a.controller.SetVolume(ctx, volume)
		},
		SetMuted: func(ctx context.Context, muted bool) error {
			return a.controller.SetMuted(ctx, muted)
		},
		SetOutput:     a.controller.SetOutput,
		Media:         a.collector.Media,
		MediaCommand:  a.controller.SendMediaCommand,
		SeekMedia:     a.controller.SeekMedia,
		Activity:      a.collector.Activity,
		SystemCommand: a.controller.RunSystemCommand,
		UnlockScreen:  unlockScreen,
		Notify:        notify,
		Say:           a.controller.Say,
		Shortcuts: func(ctx context.Context) []string {
			names, err := a.controller.Shortcuts(ctx)
			if err != nil {
				log.Printf("Mac2MQTT: %v", err)
			}
			return names
		},
		RunShortcut: a.controller.RunShortcut,
	})

	a.svcMu.Lock()
	if a.svcGen != gen || a.quitting.Load() {
		a.svcMu.Unlock()
		cancel()
		close(run.done)
		return
	}
	a.svc = mgr
	a.svcRun = run
	a.svcMu.Unlock()

	go func() {
		// Out of sight in the menu bar, the Mac would put the app into App
		// Nap within a minute, which coalesces its timers: reports would
		// come late. It keeps running while it reports, the Mac still free
		// to sleep. Released after done, which quitting waits for on the
		// main thread.
		defer mygo.Power.KeepRunning("Reporting to Home Assistant")()
		defer close(run.done)
		mgr.Run(ctx)
	}()
}

func (a *app) captureRuntime() {
	network := mygo.Network.Status()
	a.runtimeOnline.Store(network.Online)
	a.runtimeMetered.Store(network.Metered)
	a.runtimeOnBattery.Store(mygo.Power.IsOnBattery())
	a.runtimeIdleNanos.Store(int64(mygo.Power.IdleTime()))
}

func (a *app) startRuntimePoller() {
	ctx, cancel := context.WithCancel(context.Background())
	a.runtimeCancel = cancel
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.captureRuntime()
			}
		}
	}()
}

func (a *app) snapshot(ctx context.Context) system.Snapshot {
	// Read only cached main-thread values here: the MQTT service may call this
	// while the UI thread is shutting down or waiting for the service.
	return a.collector.Snapshot(ctx, system.Runtime{
		NetworkOnline:  a.runtimeOnline.Load(),
		NetworkMetered: a.runtimeMetered.Load(),
		OnBattery:      a.runtimeOnBattery.Load(),
		Idle:           time.Duration(a.runtimeIdleNanos.Load()),
		SkipMedia:      a.skipMedia.Load(),
	})
}

func (a *app) refreshSnapshot() {
	if a.collector == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		s := a.snapshot(ctx)
		a.ui(func() { a.latest.Set(s) })
	}()
}

func (a *app) setStatus(s service.Status) {
	a.ui(func() {
		a.mqttStatus.Set(s)
		a.updateTray()
	})
}

func (a *app) shutdown() {
	a.quitting.Store(true)
	if a.runtimeCancel != nil {
		a.runtimeCancel()
	}
	if a.collector != nil {
		a.collector.Close()
	}
	a.svcMu.Lock()
	run := a.svcRun
	a.svcRun = nil
	a.svc = nil
	a.svcMu.Unlock()
	if run != nil {
		run.cancel()
		select {
		case <-run.done:
		case <-time.After(2 * time.Second):
			log.Printf("Mac2MQTT: MQTT shutdown timed out")
		}
	}
	if a.tray != nil {
		a.tray.Destroy()
	}
}

func (a *app) saveSettings() {
	d := a.pendingDraft()
	d.Normalize()
	if err := d.Validate(); err != nil {
		a.settingsError.Set(err.Error())
		return
	}
	if err := d.Save(a.cfgPath); err != nil {
		a.settingsError.Set(err.Error())
		return
	}
	cleanup := cleanupTopics(a.cfg.Peek(), d)
	a.applyConfig(d)
	a.settingsError.Set("")
	a.configError = ""
	a.refreshSnapshot()
	a.restartServiceWithCleanup(cleanup)
}

// autosave saves the settings once they differ from what is saved and no
// field is being edited, as macOS's settings apply: a draft that saving
// refused is not tried again until it changes.
func (a *app) autosave() {
	if a.editing.Peek() || !a.settingsDirty() {
		return
	}
	d := a.pendingDraft()
	if a.tried != nil && reflect.DeepEqual(*a.tried, d) {
		return
	}
	a.saveSettings()
	if a.settingsError.Peek() != "" {
		a.tried = &d
	} else {
		a.tried = nil
	}
}

// cleanupTopics lists retained topics of the previous configuration that the
// new configuration no longer owns. The MQTT service clears them with empty
// retained publishes after reconnecting.
func cleanupTopics(old, next config.Config) []string {
	if strings.TrimSpace(old.Broker.Host) == "" || strings.TrimSpace(old.HomeAssistant.BaseTopic) == "" {
		return nil
	}
	var topics []string
	discoveryChanged := old.HomeAssistant.DiscoveryPrefix != next.HomeAssistant.DiscoveryPrefix || old.NodeID() != next.NodeID()
	if discoveryChanged {
		// All it may have published, the screen's lock included.
		entities := homeassistant.AllEntities(homeassistant.Options{
			BaseTopic:         old.HomeAssistant.BaseTopic,
			StateTopic:        old.StateTopic(),
			AvailabilityTopic: old.AvailabilityTopic(),
			Device: homeassistant.Device{
				ID:   old.NodeID(),
				Name: old.HomeAssistant.DeviceName,
			},
			HasBattery: true,
		})
		entities = append(entities, homeassistant.LegacyEntities()...)
		for _, entity := range entities {
			topics = append(topics, entity.DiscoveryTopic(old.HomeAssistant.DiscoveryPrefix, old.NodeID()))
		}
	}
	if old.HomeAssistant.BaseTopic != next.HomeAssistant.BaseTopic {
		if old.Reporting.Retain {
			base := strings.TrimRight(old.HomeAssistant.BaseTopic, "/")
			topics = append(topics, old.StateTopic(), base+"/media/state", base+"/media/attributes")
			for _, field := range []string{"title", "artist", "album", "duration", "position", "volume", "mute", "mediatype", "next/available", "previous/available"} {
				topics = append(topics, base+"/media/"+field)
			}
		}
		topics = append(topics, old.AvailabilityTopic())
	} else if old.Reporting.Retain && next.Reporting.Retain == false {
		topics = append(topics, old.StateTopic())
	}
	seen := make(map[string]bool, len(topics))
	out := topics[:0]
	for _, topic := range topics {
		if topic != "" && seen[topic] == false {
			seen[topic] = true
			out = append(out, topic)
		}
	}
	return out
}

// trayGlyph is the app icon's house and signal, as a menu bar glyph:
// black, which macOS tints as the menu bar wants it (a template image).
var trayGlyph = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-linejoin="round" stroke-linecap="round">
<path d="M12 3.6 L20.2 10.4 L20.2 20.2 L3.8 20.2 L3.8 10.4 Z" stroke-width="1.9"/>
<path d="M9.3 13.9 A3.8 3.8 0 0 1 14.7 13.9" stroke-width="1.8"/>
<circle cx="12" cy="16.6" r="1.25" fill="#000" stroke="none"/>
</svg>`))

// trayIcon draws the menu bar's glyph, 18 points at 2×, at a third of its
// opacity when dimmed.
func trayIcon(dimmed bool) []byte {
	opacity := float32(1)
	if dimmed {
		opacity = 0.35
	}
	img := ui.Render(func() {
		ui.Current().Root().Style(s.Background(s.Transparent))
		ui.Image(trayGlyph).Style(s.Width(18), s.Height(18), s.Opacity(opacity))
	}, 18, 18, 2)
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
