package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/discover"
	"mac2mqtt/internal/homeassistant"
	"mac2mqtt/internal/service"
	"mac2mqtt/internal/system"
	"mac2mqtt/locales"
)

func (a *app) overviewPage() {
	ui.Show(a.configured, func() {
		a.statusCard()
		a.nowPlayingCard()
		a.stateTiles()
	}, a.onboarding)
}

// overviewActions are Overview's buttons in the header.
func (a *app) overviewActions() {
	glassButton(iconRefresh, locales.Reconnect(), false).OnClick(a.restartService)
	glassButton(iconSend, locales.PublishNow(), true).Disabled(func() bool {
		return a.mqttStatus.Get().Phase != service.PhaseOnline || !a.cfg.Get().Reporting.Enabled
	}).OnClick(a.publishNow)
}

var (
	heading   = s.Of(s.FontSize(20), s.FontWeight(700), s.TextAlign(s.Center))
	lede      = s.Of(s.FontSize(13), muted, s.TextAlign(s.Center), s.MaxWidth(420))
	headline  = s.Of(s.FontSize(15), s.FontWeight(650))
	cardLine  = s.Of(s.FontSize(12), muted)
	stepMark  = s.Of(dot(24), centered, s.Background(s.Palette.Accent.Alpha(0.14)))
	stepDigit = s.Of(s.FontSize(12), s.FontWeight(700), s.TextColor(s.Palette.Accent))
)

func (a *app) onboarding() {
	group().Style(s.Padding(28, 24), s.Gap(16), s.Align(s.Center)).Children(func() {
		if appIcon != nil {
			ui.Image(appIcon).Style(s.Width(72), s.Height(72))
		}
		ui.Column().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(locales.OnboardingTitle()).Style(heading)
			ui.Text(locales.OnboardingBody()).Style(lede)
		})
		ui.Row().Style(s.Gap(10)).Children(func() {
			ui.PrimaryButton(locales.OpenMQTTSettings()).OnClick(func() { a.tab.Set(tabSettings) })
			ui.Button(locales.MqttIntegrationDocs()).OnClick(func() {
				mygo.Shell.OpenExternal("https://www.home-assistant.io/integrations/mqtt/")
			})
		})
	})
	a.foundBrokers()
	section(locales.HowItWorks(), "", func() {
		step := func(n int, title, body string) {
			ui.Row().Style(fillWidth, s.Padding(10, 14), s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Box().Style(stepMark).Children(func() {
					ui.Text(fmt.Sprint(n)).Style(stepDigit)
				})
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text(title).Style(s.FontSize(13))
					ui.Text(body).Style(caption)
				})
			})
		}
		step(1, locales.StepBrokerTitle(), locales.StepBrokerBody())
		step(2, locales.StepDiscoveryTitle(), locales.StepDiscoveryBody())
		step(3, locales.StepSaveTitle(), locales.StepSaveBody())
	})
}

// cardEnd is what the status card shows at its end: what to do about the
// status, or that all is well.
type cardEnd struct {
	kind  int
	label string
}

const (
	endNone = iota
	endAction
	endSettings
	endLive
)

func (a *app) statusCard() {
	st := a.statusMemo()
	glassCard().Style(s.Padding(16), s.Gap(14)).Children(func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			badge(func() *ui.SVG { return st.Get().glyph }, func() s.Color { return st.Get().color }, 40, true)
			ui.Column().Style(flexible, s.Gap(3)).Children(func() {
				ui.Text(func() string { return st.Get().headline }).Style(headline).ContentTransition(crossfade)
				ui.Text(func() string { return st.Get().detail }).Style(cardLine).ContentTransition(crossfade)
			})
			ui.DynamicOn(func() cardEnd {
				info := st.Get()
				switch {
				case info.action != nil:
					return cardEnd{endAction, info.actionLabel}
				case !a.cfg.Get().Reporting.Enabled:
					return cardEnd{kind: endSettings}
				case info.phase == service.PhaseOnline && info.color == colorGreen:
					return cardEnd{kind: endLive}
				}
				return cardEnd{}
			}, func(end cardEnd) {
				switch end.kind {
				case endAction:
					ui.Button(end.label).OnClick(func() {
						if act := st.Peek().action; act != nil {
							act()
						}
					})
				case endSettings:
					ui.Button(locales.OpenSettings()).OnClick(func() { a.tab.Set(tabSettings) })
				case endLive:
					ui.Box().Key("live").Style(appear).Children(func() {
						pill(locales.Live(), positive, positiveBg, true)
					})
				}
			})
		})
		ui.Show(func() bool { return a.cfg.Get().Reporting.Enabled }, func() {
			ui.Row().Style(s.Gap(1)).Dividers(s.Rule{Width: 1, Color: separator}).Children(func() {
				statusFact(locales.LastReportStatLabel(), func() string {
					if last := a.mqttStatus.Get().LastPublish; !last.IsZero() {
						return last.Local().Format("15:04:05")
					}
					return locales.Never()
				})
				statusFact(locales.ReportsStatLabel(), func() string { return fmt.Sprint(a.mqttStatus.Get().Published) })
				statusFact(locales.IntervalLabel(), func() string { return locales.EverySeconds(a.cfg.Get().Reporting.IntervalSeconds) })
				statusFact(locales.EntitiesStatLabel(), func() string { return fmt.Sprint(len(a.publishedEntities())) })
			})
		})
	})
}

var factValue = s.Of(s.FontSize(14), s.FontWeight(600), s.FontFeatures("tnum"), s.SingleLine(true))

func statusFact(label string, value func() string) {
	ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2), s.Padding(0, 12)).Children(func() {
		ui.Text(label).Style(caption, s.SingleLine(true))
		ui.Text(value).Style(factValue).ContentTransition(rolling)
	})
}

// publishedEntities lists the entities discovery publishes with the
// current settings, on this Mac. Read in a binding, it follows them.
func (a *app) publishedEntities() []homeassistant.Entity {
	cfg := a.cfg.Get()
	latest := a.latest.Get()
	return homeassistant.SystemEntities(homeassistant.Options{
		BaseTopic:        cfg.HomeAssistant.BaseTopic,
		HasBattery:       hasBattery(latest),
		HasCamera:        latest.Activity.HasCamera,
		HasMicrophone:    latest.Activity.HasMicrophone,
		HasVolume:        latest.Audio != nil,
		Disabled:         cfg.HomeAssistant.Disabled(),
		Unlock:           cfg.HomeAssistant.RemoteUnlock && a.unlockReady(),
		UnlockWithoutPIN: cfg.HomeAssistant.UnlockWithoutPIN,
	})
}

// What the Now Playing card shows beside the artwork.
const (
	playingOff = iota // Now Playing is not published
	playingNothing
	playingMedia
)

func (a *app) nowPlayingCard() {
	// What plays, as a value: what shows it changes only as it does.
	media := ui.NewMemo(func() system.MediaInfo {
		if m := a.latest.Get().Media; m != nil {
			return *m
		}
		return system.MediaInfo{}
	})
	playing := func() bool { return a.latest.Get().Media != nil }
	kind := func() int {
		switch {
		case !a.cfg.Get().HomeAssistant.Publishes(homeassistant.GroupMedia):
			return playingOff
		case !playing():
			return playingNothing
		}
		return playingMedia
	}
	// The first time an app plays, its icon is fetched, once.
	ui.Watch(func() string { return media.Get().BundleID }, func(id, _ string) { a.fetchAppIcon(id) })
	ui.Column().Style(fillWidth, s.Gap(6)).Children(func() {
		sectionTitle(iconMusic, colorPink, locales.NowPlaying())
		glassCard().Style(s.Padding(14)).Children(func() {
			ui.Row().Style(s.Gap(14), s.Align(s.Center)).Children(func() {
				ui.DynamicOn(func() *ui.Bitmap { return a.appIcon(media.Get().BundleID) }, func(icon *ui.Bitmap) {
					if icon != nil {
						// What plays, as its app's icon, whose drawing
						// leaves a margin of its own.
						ui.Image(icon).Style(s.Width(72), s.Height(72), s.Margin(-4))
					} else {
						artwork(playing)
					}
				})
				ui.Column().Style(flexible, s.Gap(3)).Children(func() {
					ui.DynamicOn(kind, func(k int) {
						title := s.Of(s.FontSize(14), s.FontWeight(600))
						switch k {
						case playingOff:
							ui.Text(locales.MediaNotPublished()).Style(title)
							ui.Text(locales.MediaNotPublishedBody()).Style(cardLine)
						case playingNothing:
							ui.Text(locales.NothingPlaying()).Style(title)
							ui.Text(locales.NothingPlayingBody()).Style(cardLine)
						default:
							a.mediaDetails(media)
						}
					})
				})
				ui.DynamicOn(kind, func(k int) {
					switch k {
					case playingOff:
						ui.Button(locales.ChooseEntities()).OnClick(func() { a.tab.Set(tabEntities) })
					case playingMedia:
						a.mediaControls(media)
					}
				})
			})
		})
	})
}

// The artwork's colors, a soft pink to a soft orange, which the progress
// of what plays takes too.
var (
	artworkFrom   = s.Hex("#e98092")
	artworkTo     = s.Hex("#f0a56b")
	artworkFill   = ui.GradientFill(ui.LinearGradient{From: artworkFrom, To: artworkTo, Angle: 135})
	progressFill  = ui.GradientFill(ui.LinearGradient{From: artworkFrom, To: artworkTo, Angle: 90})
	artworkStyle  = s.Of(s.Width(64), s.Height(64), s.Radius(14), centered, s.Background(fillColor))
	artworkGlyph  = s.Of(s.FontSize(26), muted)
	artworkActive = s.TextColor(white)
)

// artwork stands in for what plays when its app's icon is not known.
func artwork(playing func() bool) {
	ui.Box().Style(artworkStyle, s.When(playing, artworkFill)).Children(func() {
		ui.Icon(iconMusic).Style(artworkGlyph, s.When(playing, artworkActive))
	})
}

// appIcon returns the icon of the app with bundle ID id, once fetched.
// Read in a binding, it follows the icons fetched.
func (a *app) appIcon(id string) *ui.Bitmap {
	return a.appIcons.Get()[id]
}

// fetchAppIcon fetches the icon of the app with bundle ID id in the
// background, the first time it plays.
func (a *app) fetchAppIcon(id string) {
	if id == "" || a.collector == nil {
		return
	}
	if _, known := a.appIcons.Peek()[id]; known {
		return
	}
	a.setAppIcon(id, nil) // being fetched
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		data, err := a.collector.AppIcon(ctx, id)
		if err != nil {
			return
		}
		if bitmap, err := ui.DecodeBitmap(data); err == nil {
			a.ui(func() { a.setAppIcon(id, bitmap) })
		}
	}()
}

func (a *app) setAppIcon(id string, icon *ui.Bitmap) {
	a.appIcons.Update(func(icons map[string]*ui.Bitmap) map[string]*ui.Bitmap {
		next := make(map[string]*ui.Bitmap, len(icons)+1)
		for k, v := range icons {
			next[k] = v
		}
		next[id] = icon
		return next
	})
}

var (
	mediaTitle = s.Of(s.FontSize(14), s.FontWeight(650), s.MaxLines(2), s.Ellipsis("…"), flexible)
	timeLabel  = s.Of(s.FontSize(10), muted, s.FontFeatures("tnum"))
	track      = s.Of(fillWidth, s.Height(4), s.Radius(2), s.Background(fillColor))
)

func (a *app) mediaDetails(media *ui.Memo[system.MediaInfo]) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(func() string { return media.Get().Title }).Style(mediaTitle)
		ui.DynamicOn(func() bool { return media.Get().State == "playing" }, func(on bool) {
			if on {
				pill(locales.MediaPlaying(), positive, positiveBg, false)
			} else {
				pill(locales.MediaPaused(), s.Palette.TextMuted, fillColor, false)
			}
		})
	})
	by := func() string {
		m := media.Get()
		var parts []string
		for _, part := range []string{m.Artist, m.Album, m.AppName} {
			if part != "" {
				parts = append(parts, part)
			}
		}
		return strings.Join(parts, " · ")
	}
	ui.Text(by).Style(cardLine, cut).Hidden(func() bool { return by() == "" })

	// The position was read at the last report: it runs on, a second at a
	// time, until the next, as now ticks.
	now := ui.NewSignal(ui.Current().Now())
	running := func() bool {
		m := media.Get()
		return m.State == "playing" && m.PlaybackRate > 0 && m.DurationSeconds > 0 && !a.latest.Get().LastSeen.IsZero()
	}
	ui.Watch(running, func(on, _ bool) {
		if on {
			keepTime(now, time.Second)
		}
	})
	position := ui.NewMemo(func() float64 {
		m := media.Get()
		position := m.PositionSeconds
		if running() {
			// No further than a report past it, should reports stop.
			elapsed := min(now.Get().Sub(a.latest.Get().LastSeen).Seconds(), float64(a.cfg.Get().Reporting.IntervalSeconds+5))
			position += max(elapsed, 0) * m.PlaybackRate
		}
		return min(max(position, 0), m.DurationSeconds)
	})
	ui.Column().Style(fillWidth, s.Gap(3), s.Padding(4, 0, 0)).Hidden(func() bool { return media.Get().DurationSeconds <= 0 }).Children(func() {
		ui.Row().Style(track).Children(func() {
			ui.Box().Style(s.Height(s.Fill), s.Radius(2), progressFill, s.Width(func() s.Length {
				if d := media.Get().DurationSeconds; d > 0 {
					return s.Percent(float32(position.Get() / d * 100))
				}
				return 0
			}))
		})
		ui.Row().Children(func() {
			ui.Text(func() string { return clock(position.Get()) }).Style(timeLabel)
			ui.Spacer()
			ui.Text(func() string { return "-" + clock(media.Get().DurationSeconds-position.Get()) }).Style(timeLabel)
		})
	})
}

var (
	controlButton = s.Of(s.Radius(19), centered, s.TextColor(s.Palette.Text),
		s.Hover(s.Background(fillColor)), s.Disabled(s.TextColor(s.Palette.TextMuted), s.Opacity(0.4)))
	mainControl = s.Of(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText),
		s.Hover(s.Background(s.Palette.AccentHover)))
	controlsCapsule = s.Of(s.Gap(4), s.Padding(4), s.Radius(23), s.Align(s.Center), s.NoShrink(true))
)

// mediaControls are the previous, play or pause, and next buttons, as
// Control Center shows them.
func (a *app) mediaControls(media *ui.Memo[system.MediaInfo]) {
	playing := func() bool { return media.Get().State == "playing" }
	button := func(key string, glyph func() *ui.SVG, label func() string, main bool, enabled func() bool, command func() system.MediaCommand) {
		size := float32(30)
		look := controlButton
		if main {
			size, look = 38, s.Of(controlButton, mainControl)
		}
		tip := func() string {
			if !enabled() {
				return locales.NotOfferedByPlayer()
			}
			return label()
		}
		ui.ButtonBase().Key(key).Label(label).Tooltip(tip).Disabled(func() bool { return !enabled() }).
			Style(look, s.Width(size), s.Height(size), s.Radius(size/2)).Children(func() {
			ui.Icon(glyph).Style(s.FontSize(size * 0.42)).ContentTransition(crossfade)
		}).OnClick(func() { a.mediaControl(command()) })
	}
	always := func() bool { return true }
	// The controls on a capsule of glass, as Control Center's.
	ui.Row().Style(controlsCapsule).Material(glass.Glass{}).Children(func() {
		button("previous", func() *ui.SVG { return iconBackFilled }, locales.PreviousTrack, false,
			func() bool { return media.Get().CanPrevious }, func() system.MediaCommand { return system.MediaPrevious })
		button("play", func() *ui.SVG {
			if playing() {
				return iconPauseFilled
			}
			return iconPlayFilled
		}, func() string {
			if playing() {
				return locales.PauseAction()
			}
			return locales.PlayAction()
		}, true, always, func() system.MediaCommand {
			if playing() {
				return system.MediaPause
			}
			return system.MediaPlay
		})
		button("next", func() *ui.SVG { return iconForwardFilled }, locales.NextTrack, false,
			func() bool { return media.Get().CanNext }, func() system.MediaCommand { return system.MediaNext })
	})
}

// clock formats seconds as m:ss, or h:mm:ss from an hour.
func clock(seconds float64) string {
	sec := int(seconds)
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec%3600/60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// tileSpec is one tile of This Mac.
type tileSpec struct {
	id                   string
	glyph                *ui.SVG
	tint                 s.Color
	label, value, detail string
}

// tileSpecs describes the tiles of This Mac. Read in a binding, it
// follows what the Mac reports.
func (a *app) tileSpecs() []tileSpec {
	snap := a.latest.Get()
	collecting := snap.LastSeen.IsZero()
	var tiles []tileSpec

	detail, tint := locales.InternetRouteAvailable(), colorBlue
	switch {
	case collecting:
		detail = locales.WaitingFirstReport()
	case !snap.Network.Online:
		detail, tint = locales.NoInternetRoute(), colorRed
	case snap.Network.Metered:
		detail = locales.MeteredConnection()
	}
	tiles = append(tiles, tileSpec{"network", iconNetwork, tint, locales.MetricNetwork(), a.groupValue(homeassistant.GroupNetwork), detail})

	glyph, detail := iconPower, locales.PowerSource()
	if snap.Power.BatteryPercent != nil {
		glyph, detail = iconBattery, localizedPowerSource(snap.Power.Source)
	}
	tiles = append(tiles, tileSpec{"power", glyph, colorGreen, locales.MetricPower(), a.groupValue(homeassistant.GroupPower), detail})

	// Under the volume, where sound goes: muted, and through which output.
	glyph, detail, value := iconVolume, locales.Unmuted(), locales.AudioUnavailable()
	if snap.Audio == nil {
		detail = locales.NoOutputDeviceReadable()
	} else {
		value = fmt.Sprintf("%d%%", snap.Audio.Volume)
		if snap.Audio.Muted {
			glyph, detail = iconMuted, locales.Muted()
		}
	}
	switch {
	case snap.Output != "" && snap.Audio != nil && snap.Audio.Muted:
		detail = locales.Muted() + " · " + snap.Output
	case snap.Output != "":
		detail = snap.Output
	}
	tiles = append(tiles, tileSpec{"volume", glyph, colorPink, locales.MetricVolume(), value, detail})

	glyph, value, detail = iconUnlock, locales.Unlocked(), localizedIdle(snap.Session.IdleSeconds)
	switch {
	case collecting:
		value, detail = locales.Collecting(), locales.WaitingSessionState()
	case snap.Session.Locked:
		glyph, value = iconLock, locales.Locked()
	}
	tiles = append(tiles, tileSpec{"screen", glyph, colorPurple, locales.MetricScreen(), value, detail})

	// Only a Mac with a camera or a microphone has them to be in use.
	if hasCameraOrMicrophone(snap) {
		glyph, tint = iconCamera, colorGray
		if !snap.Activity.HasCamera || snap.Activity.MicrophoneInUse && !snap.Activity.CameraInUse {
			glyph = iconMic
		}
		if snap.Activity.CameraInUse || snap.Activity.MicrophoneInUse {
			tint = colorRed
		}
		tiles = append(tiles, tileSpec{"activity", glyph, tint, activityLabel(snap), a.groupValue(homeassistant.GroupActivity), locales.ActivityDetail()})
	}

	value, tint, detail = locales.DisplayAwake(), colorTeal, locales.DisplaysCount(snap.Display.Count)
	switch {
	case collecting:
		value, detail = locales.Collecting(), locales.WaitingSessionState()
	case snap.Display.Count == 0:
		// Its power cut at the plug: macOS shows on a placeholder.
		value, tint, detail = locales.DisplayNone(), colorGray, locales.DisplayNoneDetail()
	case !snap.Display.Awake:
		value, tint = locales.DisplayAsleep(), colorGray
	}
	tiles = append(tiles, tileSpec{"display", iconDisplay, tint, locales.MetricDisplay(), value, detail})
	return tiles
}

// Three equal columns: a last tile alone keeps a column's width.
var tileGrid = s.Of(s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(10), fillWidth)

func (a *app) stateTiles() {
	specs := ui.NewMemoFunc(a.tileSpecs, slices.Equal)
	ids := ui.NewMemoFunc(func() []string {
		var ids []string
		for _, t := range specs.Get() {
			ids = append(ids, t.id)
		}
		return ids
	}, slices.Equal)
	ui.Column().Style(fillWidth, s.Gap(6)).Children(func() {
		sectionTitle(iconLaptop, colorBlue, locales.ThisMac())
		ui.Box().Style(tileGrid).Children(func() {
			// Keyed by what they show: the camera's tile comes and goes
			// among them, and the others keep theirs, changing in place.
			ui.For(ids, func(id string) string { return id }, func(id string) {
				spec := ui.NewMemo(func() tileSpec {
					for _, t := range specs.Get() {
						if t.id == id {
							return t
						}
					}
					return tileSpec{id: id}
				})
				tile(spec)
			})
		})
	})
}

// hasCameraOrMicrophone reports whether the Mac has either, built in or
// plugged in.
func hasCameraOrMicrophone(snap system.Snapshot) bool {
	return snap.Activity.HasCamera || snap.Activity.HasMicrophone
}

// activityLabel names what the Mac has of a camera and a microphone.
func activityLabel(snap system.Snapshot) string {
	switch {
	case !snap.Activity.HasCamera:
		return locales.MetricMicrophone()
	case !snap.Activity.HasMicrophone:
		return locales.MetricCamera()
	}
	return locales.MetricActivity()
}

var (
	// Sized by its grid cell, which it fills; MinWidth lets text shorten
	// rather than widen the column.
	tileStyle  = s.Of(s.MinWidth(0), s.Padding(12, 14), s.Gap(8))
	tileLabel  = s.Of(s.FontSize(12), muted, cut, s.Shrink(1), s.MinWidth(0))
	tileValue  = s.Of(s.FontSize(17), s.FontWeight(650), cut)
	tileDetail = s.Of(caption, cut)
)

func tile(spec *ui.Memo[tileSpec]) {
	card().Style(tileStyle).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			badge(func() *ui.SVG { return spec.Get().glyph }, func() s.Color { return spec.Get().tint }, 24, true)
			ui.Text(func() string { return spec.Get().label }).Style(tileLabel)
		})
		ui.Column().Style(s.Gap(1)).Children(func() {
			ui.Text(func() string { return spec.Get().value }).Style(tileValue).ContentTransition(crossfade)
			ui.Text(func() string { return spec.Get().detail }).Style(tileDetail).ContentTransition(crossfade)
		})
	})
}

// groupValue sums up the current state of an entity group in a few words.
// Read in a binding, it follows what the Mac reports.
func (a *app) groupValue(group string) string {
	snap := a.latest.Get()
	if snap.LastSeen.IsZero() {
		return locales.Collecting()
	}
	switch group {
	case homeassistant.GroupNetwork:
		if snap.Network.Online {
			return locales.NetworkOnline()
		}
		return locales.NetworkOffline()
	case homeassistant.GroupPower:
		if snap.Power.BatteryPercent != nil {
			v := fmt.Sprintf("%.0f%%", *snap.Power.BatteryPercent)
			if snap.Power.Charging != nil && *snap.Power.Charging {
				v += " · " + locales.ChargingStatus()
			}
			return v
		}
		return localizedPowerSource(snap.Power.Source)
	case homeassistant.GroupSession:
		if snap.Session.Locked {
			return locales.Locked()
		}
		return locales.Unlocked()
	case homeassistant.GroupAudio:
		if snap.Audio == nil {
			return locales.AudioUnavailable()
		}
		if snap.Audio.Muted {
			return locales.Muted()
		}
		return fmt.Sprintf("%d%%", snap.Audio.Volume)
	case homeassistant.GroupMedia:
		if snap.Media == nil {
			return locales.MediaIdle()
		}
		if snap.Media.State == "playing" {
			return locales.MediaPlaying()
		}
		return locales.MediaPaused()
	case homeassistant.GroupActivity:
		switch {
		case snap.Activity.CameraInUse && snap.Activity.MicrophoneInUse:
			return locales.CameraAndMicInUse()
		case snap.Activity.CameraInUse:
			return locales.CameraInUse()
		case snap.Activity.MicrophoneInUse:
			return locales.MicInUse()
		}
		return locales.NotInUse()
	case homeassistant.GroupNotify:
		return ""
	case homeassistant.GroupShortcuts:
		return ""
	case homeassistant.GroupDiagnostics:
		return locales.VersionShort(a.version)
	}
	return ""
}

func hasBattery(snap system.Snapshot) bool {
	return snap.Power.BatteryPercent != nil || snap.Power.Charging != nil
}

func localizedPowerSource(source string) string {
	switch source {
	case "AC":
		return locales.PowerAC()
	case "Battery":
		return locales.PowerBattery()
	case "":
		return locales.Unknown()
	default:
		return source
	}
}

func localizedIdle(seconds int64) string {
	if seconds < 60 {
		return locales.IdleSeconds(int(seconds))
	}
	if seconds < 3600 {
		return locales.IdleMinutes(int(seconds / 60))
	}
	return locales.IdleHoursMinutes(int(seconds/3600), int(seconds%3600/60))
}

// foundBrokers offers the brokers found on the network, to start from one
// rather than type its address.
func (a *app) foundBrokers() {
	footer := func() string {
		if !a.searching.Get() && len(a.found.Get()) == 0 {
			return locales.NoBrokersFound()
		}
		return ""
	}
	section(locales.OnYourNetwork(), footer, func() {
		ui.Show(a.searching, func() {
			row(locales.SearchingBrokers(), "", nil)
		}, func() {
			ui.For(a.found, discover.Broker.Address, func(b discover.Broker) {
				row(b.Name, b.Address(), func() {
					ui.Button(locales.UseBroker()).OnClick(func() { a.useBroker(b) })
				})
			})
			ui.Show(func() bool { return len(a.found.Get()) == 0 }, func() {
				row(locales.NoneFound(), "", func() {
					ui.Button(locales.SearchAgain()).OnClick(a.findBrokers)
				})
			})
		})
	})
}
