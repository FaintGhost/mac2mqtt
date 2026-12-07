package main

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/service"
	"mac2mqtt/internal/system"
)

// TestSiteAssets writes the website's screenshots and icons into site/assets
// when MAC2MQTT_SITE is set: MAC2MQTT_SITE=1 go test -run TestSiteAssets .
func TestSiteAssets(t *testing.T) {
	if os.Getenv("MAC2MQTT_SITE") == "" {
		t.Skip("set MAC2MQTT_SITE to write site/assets")
	}
	defer i18n.SetLocaleFunc(func() string { return "en" })
	for _, shot := range []struct {
		name string
		tab  int
	}{{"overview", tabOverview}, {"entities", tabEntities}} {
		for _, lang := range []string{"en", "zh"} {
			for _, dark := range []bool{false, true} {
				locale := map[string]string{"en": "en", "zh": "zh-Hans"}[lang]
				i18n.SetLocaleFunc(func() string { return locale })
				a := siteApp()
				a.tab.Set(shot.tab)
				tt := ui.NewTester(func() {
					a.view()
					trafficLights()
				}, 820, 600)
				tt.SetScale(2)
				tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 88})
				tt.SetDark(dark)
				tt.Frame()
				tt.Frame()
				theme := "light"
				if dark {
					theme = "dark"
				}
				writePNG(t, filepath.Join("site", "assets", shot.name+"-"+lang+"-"+theme+".png"), windowCorners(tt.Image(), 2*windowRadius))
			}
		}
	}
	writePNG(t, filepath.Join("site", "assets", "og.png"), renderOG())
	// The icons, from resources/icon.png's design.
	for name, size := range map[string]int{"icon.png": 1024, "apple-touch-icon.png": 180, "favicon.png": 64} {
		writePNG(t, filepath.Join("site", "assets", name), renderIcon(size))
	}
	icon, err := os.ReadFile("resources/icon.svg")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("site", "assets", "icon.svg"), icon, 0o644); err != nil {
		t.Fatal(err)
	}
}

// siteApp is a Mac as the website shows it: a broker on the local network,
// music playing, a camera and a microphone.
func siteApp() *app {
	a := connectedTestApp()
	cfg := a.cfg.Peek()
	cfg.Broker.Host = "homeassistant.local"
	cfg.HomeAssistant.BaseTopic = "mac2mqtt/studio"
	cfg.HomeAssistant.DeviceName = "Studio"
	a.applyConfig(cfg)
	when := time.Date(2026, 11, 3, 21, 42, 8, 0, time.Local)
	a.mqttStatus.Update(func(st service.Status) service.Status {
		st.Published, st.LastPublish = 1284, when
		return st
	})
	snap := a.latest.Peek()
	snap.LastSeen = when
	snap.Session.IdleSeconds = 8
	snap.Audio = &system.AudioState{Volume: 42}
	snap.Output = "Studio Display Speakers"
	snap.Activity = system.ActivityInfo{HasCamera: true, HasMicrophone: true}
	snap.Media = &system.MediaInfo{
		State: "playing", Title: "Come Away With Me", Artist: "Norah Jones", Album: "Come Away With Me",
		AppName: "Music", DurationSeconds: 198, PositionSeconds: 106, PlaybackRate: 1,
		CanPrevious: true, CanNext: true,
	}
	a.latest.Set(snap)
	return a
}

// trafficLights draws the window's close, minimize and zoom buttons, which
// macOS draws over the window and a test does not.
func trafficLights() {
	for i, color := range []string{"#ff5f57", "#febc2e", "#28c840"} {
		ui.Box().Style(s.Position(s.Absolute), s.Left(float32(20+i*20)), s.Top(20), s.Width(12), s.Height(12), s.Radius(6),
			s.Background(s.Hex(color)), s.BorderWidth(0.5), s.BorderColor(s.RGBA(0, 0, 0, 0.12))).PassThrough(true)
	}
}

// windowCorners rounds an image's corners to a window's radius, in pixels,
// leaving them transparent.
func windowCorners(img *image.RGBA, r int) *image.RGBA {
	b := img.Bounds()
	for y := 0; y < r; y++ {
		for x := 0; x < r; x++ {
			dx, dy := float64(r-x)-0.5, float64(r-y)-0.5
			if math.Hypot(dx, dy) <= float64(r) {
				continue
			}
			for _, p := range [][2]int{{x, y}, {b.Max.X - 1 - x, y}, {x, b.Max.Y - 1 - y}, {b.Max.X - 1 - x, b.Max.Y - 1 - y}} {
				img.SetRGBA(p[0], p[1], color.RGBA{})
			}
		}
	}
	return img
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// renderOG draws the picture links to the website show, 1200 by 630: what
// the app is, beside its window, as flat as the website.
func renderOG() *image.RGBA {
	i18n.SetLocaleFunc(func() string { return "en" })
	a := siteApp()
	tt := ui.NewTester(func() {
		a.view()
		trafficLights()
	}, 820, 600)
	tt.SetScale(2)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 88})
	tt.Frame()
	tt.Frame()
	tt.Advance(time.Second)
	window := ui.NewBitmap(windowCorners(tt.Image(), 2*windowRadius))
	ink, muted, line, surface := s.Hex("#0a0b0d"), s.Hex("#5f646b"), s.Hex("#e8e9eb"), s.Hex("#f7f7f8")
	return ui.Render(func() {
		c := ui.Current()
		c.Root().Style(s.Background(s.RGB(255, 255, 255)))
		ui.Column().Style(s.Position(s.Absolute), s.Left(72), s.Top(0), s.Bottom(0), s.Width(470), s.Justify(s.Center), s.Gap(22)).Children(func() {
			ui.Row().Style(s.Gap(14), s.Align(s.Center)).Children(func() {
				ui.Image(appIcon).Style(s.Width(52), s.Height(52))
				ui.Text("Mac2MQTT").Style(s.FontSize(30), s.FontWeight(600), s.LetterSpacing(-0.4), s.TextColor(ink))
			})
			ui.Text("Your Mac, in Home Assistant.").Style(s.FontSize(62), s.FontWeight(650), s.LineHeight(1.02), s.LetterSpacing(-2.6), s.TextColor(ink))
			ui.Text("A native menu bar app that reports your Mac to Home Assistant over MQTT, and lets Home Assistant control it.").
				Style(s.FontSize(21), s.LineHeight(1.45), s.TextColor(muted))
		})
		ui.Box().Style(s.Position(s.Absolute), s.Left(600), s.Top(70), s.Padding(14), s.Radius(18), s.Background(surface), s.BorderWidth(1), s.BorderColor(line)).Children(func() {
			ui.Image(window).Style(s.Width(697), s.Height(510))
		})
	}, 1200, 630, 1)
}
