package main

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mac2mqtt/locales"
)

func (a *app) aboutPage() {
	ui.Column().Style(fillWidth, s.Padding(8, 0, 4), s.Gap(8), s.Align(s.Center)).Children(func() {
		if appIcon != nil {
			ui.Image(appIcon).Style(s.Width(88), s.Height(88))
		}
		ui.Text(locales.AppName()).Style(s.FontSize(22), s.FontWeight(700))
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(locales.VersionLabel(a.version)).Style(s.FontSize(12), muted)
			label := func() string {
				if v := a.availableUpdate.Get(); v != "" {
					return locales.MenuUpdateTo(v)
				}
				return locales.CheckForUpdates()
			}
			ui.ButtonBase().Label(label).Style(s.TextColor(s.Palette.Accent)).Children(func() {
				ui.Text(label).Style(s.FontSize(12))
			}).OnClick(updater.CheckForUpdates)
		})
		ui.Text(locales.AboutBody()).Style(lede)
		ui.Row().Style(s.Gap(8), s.Padding(6, 0, 0)).Children(func() {
			glassButton(iconHome, locales.HomeAssistantMQTT(), false).OnClick(func() {
				mygo.Shell.OpenExternal("https://www.home-assistant.io/integrations/mqtt/")
			})
			glassButton(iconLink, locales.MyGoFramework(), false).OnClick(func() {
				mygo.Shell.OpenExternal("https://github.com/egoist/mygo")
			})
		})
	})
	base := func() string { return a.cfg.Get().HomeAssistant.BaseTopic }
	section(locales.Topics(), locales.TopicsDescription(), func() {
		valueRow(locales.TopicStateLabel(), func() string { return a.cfg.Get().StateTopic() }, true)
		valueRow(locales.TopicAvailabilityLabel(), func() string { return a.cfg.Get().AvailabilityTopic() }, true)
		valueRow(locales.TopicMediaLabel(), func() string { return base() + "/media/state · /media/attributes" }, true)
		valueRow(locales.TopicVolumeLabel(), func() string { return base() + "/volume/set" }, true)
		valueRow(locales.TopicMuteLabel(), func() string { return base() + "/mute/set" }, true)
		valueRow(locales.TopicRefreshLabel(), func() string { return base() + "/refresh" }, true)
	})
	section("", locales.QuitBody(), func() {
		row(locales.QuitApp(), "", func() {
			ui.Button(locales.Quit()).OnClick(mygo.App.Quit)
		})
	})
}
