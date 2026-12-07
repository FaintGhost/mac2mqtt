package main

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/config"
	"mac2mqtt/internal/homeassistant"
	"mac2mqtt/internal/service"
	"mac2mqtt/internal/system"
)

// The view runs once, and what it shows follows the app's signals through
// bindings. Each case changes the state under a mounted view, and wants
// the window to show what a view mounted in the new state shows: what a
// read outside a binding would leave behind shows as a difference.
func TestViewFollowsState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		base   func() *app
		change func(a *app)
	}{
		{"onboarding becomes connected", testApp, connect},
		{"overview follows status and report", connectedOn(tabOverview), func(a *app) {
			a.mqttStatus.Set(service.Status{Phase: service.PhaseError, LastError: "connection refused", Published: 7})
			a.latest.Update(func(snap system.Snapshot) system.Snapshot {
				snap.Media = nil
				snap.Display.Awake = false
				snap.Session.Locked = true
				snap.Audio = &system.AudioState{Volume: 60, Muted: true}
				snap.Output = "AirPods"
				// The camera's tile comes in among the others.
				snap.Activity = system.ActivityInfo{HasCamera: true, HasMicrophone: true, CameraInUse: true}
				return snap
			})
		}},
		{"overview follows what plays", connectedOn(tabOverview), func(a *app) {
			a.latest.Update(func(snap system.Snapshot) system.Snapshot {
				m := *snap.Media
				m.State, m.Title, m.Artist, m.CanNext = "paused", "Another Track", "Someone", true
				snap.Media = &m
				return snap
			})
		}},
		{"overview with reporting off", connectedOn(tabOverview), func(a *app) {
			a.editConfig(func(c *config.Config) { c.Reporting.Enabled = false })
			a.mqttStatus.Set(service.Status{Phase: service.PhaseIdle})
		}},
		{"entities follow the groups", connectedOn(tabEntities), func(a *app) {
			a.editConfig(func(c *config.Config) { c.HomeAssistant.SetPublishes(homeassistant.GroupMedia, false) })
			for i, g := range entityGroups {
				a.publishing[i].Set(a.cfg.Peek().HomeAssistant.Publishes(g.id))
			}
			a.latest.Update(func(snap system.Snapshot) system.Snapshot {
				snap.Activity = system.ActivityInfo{HasMicrophone: true}
				return snap
			})
		}},
		{"settings follow their state", connectedOn(tabSettings), func(a *app) {
			a.loginNeedsApproval.Set(true)
			a.testResult.Set("Connected to 192.168.1.10:1883")
			a.availableUpdate.Set("9.9.9")
			// The draft changes: autosaving refuses it, and says why, as
			// a view mounted with it does at once.
			a.draft.host.Set("")
			a.draft.tls.Set(true)
			a.draft.remoteUnlock.Set(true)
		}},
		{"tabs switch", connectedOn(tabOverview), func(a *app) { a.tab.Set(tabAbout) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := tc.base()
			live := mount(changed)
			tc.change(changed)
			settle(live)

			fresh := tc.base()
			tc.change(fresh)
			want := mount(fresh)
			settle(want)

			sameWindow(t, live, want)
			cleanGraph(t, live)
			cleanGraph(t, want)
		})
	}
}

// The language changes in place, as the window's does.
func TestViewFollowsLanguage(t *testing.T) {
	defer i18n.SetLocaleFunc(func() string { return "en" })
	i18n.SetLocaleFunc(func() string { return "en" })
	live := mount(connectedOn(tabSettings)())
	live.SetLocale("zh-Hans")
	settle(live)

	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	want := mount(connectedOn(tabSettings)())
	want.SetLocale("zh-Hans")
	// The Tester's language stays the catalogs' until the next says none.
	defer want.SetLocale("")
	settle(want)

	sameWindow(t, live, want)
	cleanGraph(t, live)
}

func connectedOn(tab int) func() *app {
	return func() *app {
		a := connectedTestApp()
		a.tab.Set(tab)
		return a
	}
}

func mount(a *app) *ui.Tester {
	tt := ui.NewTester(a.view, 820, 660)
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 88})
	tt.Frame()
	tt.Frame()
	return tt
}

// settle runs the frames a change asks for, and its transitions to rest.
func settle(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
}

func sameWindow(t *testing.T, got, want *ui.Tester) {
	t.Helper()
	if g, w := got.Texts(), want.Texts(); !slices.Equal(g, w) {
		t.Errorf("texts differ from a view mounted in the state:\n got %q\nwant %q", g, w)
	}
	if n, box := pixelsApart(got.Image(), want.Image()); n > 0 {
		t.Errorf("%d pixels differ from a view mounted in the state, within %v", n, box)
	}
}

// cleanGraph wants none of what the Tester finds of reads that never
// update, effects that never run again, and writes that belong in
// handlers.
func cleanGraph(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for name, found := range map[string][]string{
		"untracked reads": tt.Untracked(),
		"static effects":  tt.StaticEffects(),
		"owned writes":    tt.OwnedWrites(),
		"store writes":    tt.StoreWrites(),
	} {
		if len(found) > 0 {
			t.Errorf("%s: %q", name, found)
		}
	}
}

// pixelsApart counts the pixels of a and b more than a little apart, and
// the box they are in.
func pixelsApart(a, b *image.RGBA) (int, image.Rectangle) {
	if a.Bounds() != b.Bounds() {
		return a.Bounds().Dx() * a.Bounds().Dy(), a.Bounds()
	}
	n, box := 0, image.Rectangle{}
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			i := a.PixOffset(x, y)
			for c := range 3 {
				d := int(a.Pix[i+c]) - int(b.Pix[i+c])
				if d > 24 || d < -24 {
					n++
					box = box.Union(image.Rect(x, y, x+1, y+1))
					break
				}
			}
		}
	}
	return n, box
}

// What plays runs on between reports, a second at a time, and stops as it
// pauses or its page goes.
func TestPlayingPositionTicks(t *testing.T) {
	a := connectedOn(tabOverview)()
	start := time.Unix(1_000_000, 0) // the Tester's clock
	a.latest.Update(func(snap system.Snapshot) system.Snapshot {
		snap.LastSeen = start
		snap.Media = &system.MediaInfo{State: "playing", Title: "Song", DurationSeconds: 300, PositionSeconds: 100, PlaybackRate: 1}
		return snap
	})
	tt := mount(a)
	if !tt.HasExactText("1:40") {
		t.Fatalf("position not shown; texts: %q", tt.Texts())
	}
	tt.Advance(3 * time.Second)
	if !tt.HasExactText("1:43") || !tt.HasExactText("-3:17") {
		t.Fatalf("position did not run on; texts: %q", tt.Texts())
	}

	a.latest.Update(func(snap system.Snapshot) system.Snapshot {
		m := *snap.Media
		m.State, m.PositionSeconds = "paused", 103
		snap.Media = &m
		return snap
	})
	settle(tt)
	tt.Advance(3 * time.Second)
	if !tt.HasExactText("1:43") {
		t.Errorf("position ran on while paused; texts: %q", tt.Texts())
	}
	settle(tt)
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Errorf("still ticking while paused: frame requested %v, %d timers", tt.FrameRequested(), tt.Timers())
	}

	a.latest.Update(func(snap system.Snapshot) system.Snapshot {
		m := *snap.Media
		m.State = "playing"
		snap.Media = &m
		return snap
	})
	settle(tt)
	a.tab.Set(tabAbout)
	settle(tt)
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Errorf("still ticking with the page gone: frame requested %v, %d timers", tt.FrameRequested(), tt.Timers())
	}
	cleanGraph(t, tt)
}
