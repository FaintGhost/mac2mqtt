package main

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/homeassistant"
	"mac2mqtt/locales"
)

// entityGroup is how the app shows a group of entities.
type entityGroup struct {
	id    string
	glyph *ui.SVG
	tint  s.Color
	title func() string
	about func() string
}

var entityGroups = []entityGroup{
	{homeassistant.GroupNetwork, iconNetwork, colorBlue, locales.GroupNetworkTitle, locales.GroupNetworkBody},
	{homeassistant.GroupPower, iconPower, colorGreen, locales.GroupPowerTitle, locales.GroupPowerBody},
	{homeassistant.GroupSession, iconLock, colorPurple, locales.GroupSessionTitle, locales.GroupSessionBody},
	{homeassistant.GroupActivity, iconCamera, colorRed, locales.GroupActivityTitle, locales.GroupActivityBody},
	{homeassistant.GroupAudio, iconVolume, colorPink, locales.GroupAudioTitle, locales.GroupAudioBody},
	{homeassistant.GroupMedia, iconMusic, colorOrange, locales.GroupMediaTitle, locales.GroupMediaBody},
	{homeassistant.GroupNotify, iconBell, colorTeal, locales.GroupNotifyTitle, locales.GroupNotifyBody},
	{homeassistant.GroupShortcuts, iconShortcuts, colorIndigo, locales.GroupShortcutsTitle, locales.GroupShortcutsBody},
	{homeassistant.GroupDiagnostics, iconDiagnostics, colorGray, locales.GroupDiagnosticsTitle, locales.GroupDiagnosticsBody},
}

// shown reports whether the group shows: without a camera or a
// microphone, there is nothing of Activity to choose. Read in a binding,
// it follows what the Mac reports.
func (a *app) shown(g entityGroup) bool {
	return g.id != homeassistant.GroupActivity || hasCameraOrMicrophone(a.latest.Get())
}

var (
	entityRow   = s.Of(fillWidth, s.MinHeight(52), s.Padding(8, 14), s.Gap(12), s.Align(s.Center))
	entityValue = s.Of(s.FontSize(12), muted, cut, s.MaxWidth(150))
)

func (a *app) entitiesPage() {
	a.entitiesSummary()
	section(locales.PublishedToHomeAssistant(), "", func() {
		for i, g := range entityGroups {
			on := a.publishing[i]
			ui.Show(func() bool { return a.shown(g) }, func() {
				ui.Row().Key(g.id).Style(entityRow).Children(func() {
					badge(g.glyph, g.tint, 28, true)
					ui.Column().Style(rowTitles).Children(func() {
						ui.Text(g.title).Style(s.FontSize(13), s.When(func() bool { return !on.Get() }, muted))
						ui.Text(g.about).Style(caption)
					})
					ui.Text(func() string {
						if !on.Get() {
							return locales.GroupOff()
						}
						return a.groupValue(g.id)
					}).Style(entityValue).ContentTransition(crossfade)
					ui.Switch(on, "").Label(g.title()).OnChange(func() { a.setPublishes(g.id, on.Peek()) })
				})
			})
		}
	})
	ui.Show(func() bool { return a.cfg.Get().HomeAssistant.Publishes(homeassistant.GroupMedia) }, a.mediaPlayerSection)
	section(locales.HomeAssistantTitle(), locales.RefreshAlwaysPublished(), func() {
		valueRow(locales.DeviceLabel(), func() string { return a.cfg.Get().HomeAssistant.DeviceName }, false)
		valueRow(locales.DiscoveryLabel(), func() string { return a.cfg.Get().HomeAssistant.DiscoveryPrefix }, true)
		valueRow(locales.StateTopicLabel(), func() string { return a.cfg.Get().StateTopic() }, true)
		valueRow(locales.EntitiesStatLabel(), func() string { return locales.EntityCount(len(a.publishedEntities())) }, false)
	})
}

var groupCount = s.Of(s.FontSize(11.5), s.FontWeight(600), muted, s.Padding(3, 10), s.Radius(11), s.Background(fillColor),
	s.SingleLine(true), s.NoShrink(true))

// entitiesSummary heads the page: how many entities Home Assistant has from
// this Mac, and how many groups are on and off. Counts, not a progress:
// nothing is left to finish.
func (a *app) entitiesSummary() {
	type counts struct{ on, off int }
	count := ui.NewMemo(func() counts {
		var n counts
		for i, g := range entityGroups {
			if !a.shown(g) {
				continue
			}
			if a.publishing[i].Get() {
				n.on++
			} else {
				n.off++
			}
		}
		return n
	})
	group().Style(s.Padding(16)).Children(func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			badge(iconEntities, colorBlue, 40, true)
			ui.Column().Style(flexible, s.Gap(3)).Children(func() {
				ui.Text(func() string { return locales.EntitiesSummary(len(a.publishedEntities())) }).Style(headline).ContentTransition(rolling)
				ui.Text(locales.EntitiesSummaryBody()).Style(cardLine)
			})
			ui.Text(func() string { return locales.GroupsOn(count.Get().on) }).Key("on").Style(groupCount).ContentTransition(rolling)
			ui.Show(func() bool { return count.Get().off > 0 }, func() {
				ui.Box().Key("off").Style(appear).Children(func() {
					ui.Text(func() string { return locales.GroupsOff(count.Get().off) }).Style(groupCount).ContentTransition(rolling)
				})
			})
		})
	})
}

// mediaPlayerSection explains the two ways to a media_player entity in
// Home Assistant, whose MQTT integration has none of its own.
func (a *app) mediaPlayerSection() {
	section(locales.MediaPlayerTitle(), locales.MediaPlayerFooter(), func() {
		row(locales.HacsPlayerTitle(), locales.HacsPlayerBody(), func() {
			ui.Button(locales.OpenIntegration()).OnClick(func() {
				mygo.Shell.OpenExternal("https://github.com/bkbilly/mqtt_media_player")
			})
		})
		row(locales.UniversalPlayerTitle(), locales.UniversalPlayerBody(), func() {
			ui.Button(func() string {
				if a.copiedYAML.Get() {
					return locales.Copied()
				}
				return locales.CopyYAML()
			}).OnClick(func() {
				cfg := a.cfg.Peek()
				mygo.Clipboard.WriteText(homeassistant.UniversalMediaPlayerYAML(homeassistant.Options{
					BaseTopic: cfg.HomeAssistant.BaseTopic,
					Device:    homeassistant.Device{ID: cfg.NodeID(), Name: cfg.HomeAssistant.DeviceName},
				}))
				a.copiedYAML.Set(true)
			})
		})
	})
}
