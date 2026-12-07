package main

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/service"
	"mac2mqtt/internal/system"
)

// TestSnapshots writes PNGs of each page, light and dark, into the directory
// MAC2MQTT_SNAPSHOTS names, to look at the design without opening a window.
func TestSnapshots(t *testing.T) {
	dir := os.Getenv("MAC2MQTT_SNAPSHOTS")
	if dir == "" {
		t.Skip("set MAC2MQTT_SNAPSHOTS to a directory to write snapshots")
	}
	for _, page := range []struct {
		name string
		tab  int
		app  func() *app
	}{
		{"onboarding", 0, testApp},
		{"overview", 0, connectedTestApp},
		{"entities", tabEntities, connectedTestApp},
		{"settings", tabSettings, connectedTestApp},
		{"about", tabAbout, connectedTestApp},
		{"overview-zh", tabOverview, connectedTestApp},
		{"entities-zh", tabEntities, connectedTestApp},
		{"settings-scrolled", tabSettings, connectedTestApp},
		{"settings-unlock-zh", tabSettings, func() *app {
			a := connectedTestApp()
			cfg := a.cfg.Peek()
			cfg.HomeAssistant.RemoteUnlock = true
			a.applyConfig(cfg)
			return a
		}},
	} {
		for _, dark := range []bool{false, true} {
			a := page.app()
			a.tab.Set(page.tab)
			tt := ui.NewTester(a.view, 820, 660)
			tt.SetScale(2)
			tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 88})
			tt.SetDark(dark)
			if strings.HasSuffix(page.name, "-zh") {
				tt.SetLocale("zh-Hans")
			} else {
				tt.SetLocale("en")
			}
			tt.Frame()
			tt.Frame() // the second knows the window's size, for the scroll's edge
			if strings.HasSuffix(page.name, "-scrolled") {
				tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 130)
				tt.Frame()
			}
			if strings.HasPrefix(page.name, "settings-unlock") {
				tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 1000)
				tt.Frame()
			}
			tt.Advance(time.Second) // past the transitions, at rest
			name := page.name
			if dark {
				name += "-dark"
			}
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
			tt.SetLocale("")
		}
	}
}

func connectedTestApp() *app {
	a := testApp()
	connect(a)
	return a
}

// connect gives a the state of a Mac reporting to a broker: configured,
// online, and with a report of what it is doing.
func connect(a *app) {
	a.configError = ""
	a.settingsError.Set("")
	cfg := a.cfg.Peek()
	cfg.Broker.Host = "192.168.1.10"
	cfg.HomeAssistant.BaseTopic = "mac2mqtt/mac-mini"
	cfg.HomeAssistant.DeviceName = "mac-mini"
	a.applyConfig(cfg)
	a.mqttStatus.Set(service.Status{Phase: service.PhaseOnline, Published: 128, LastPublish: time.Date(2026, 10, 25, 19, 30, 15, 0, time.Local)})
	a.latest.Set(system.Snapshot{
		LastSeen: time.Date(2026, 10, 25, 19, 30, 15, 0, time.Local),
		Device:   system.DeviceInfo{Hostname: "mac-mini", OSVersion: "27.0.1", Arch: "arm64"},
		Network:  system.NetworkInfo{Online: true},
		Power:    system.PowerInfo{Source: "AC"},
		Session:  system.SessionInfo{IdleSeconds: 42},
		Display:  system.DisplayInfo{Awake: true, Count: 1},
		Audio:    &system.AudioState{Volume: 35},
		Media: &system.MediaInfo{
			State: "playing", Title: "“超微距”下的瑞士长什么样？", Artist: "Mediastorm影视飓风",
			AppName: "Google Chrome", DurationSeconds: 1368.961, PositionSeconds: 412.5, PlaybackRate: 1,
		},
	})
}
