package main

import (
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/config"
	"mac2mqtt/internal/system"
	"mac2mqtt/locales"
)

const fieldWidth = 240

var (
	fieldStyle = s.Width(fieldWidth)
	danger     = s.TextColor(s.Palette.Danger)
)

// pendingSave is what autosaving follows: the settings as edited, and
// whether a field is being edited.
type pendingSave struct {
	draft   config.Config
	editing bool
}

func samePendingSave(x, y pendingSave) bool {
	return x.editing == y.editing && reflect.DeepEqual(x.draft, y.draft)
}

func (a *app) settingsPage() {
	d := a.draft
	// The text fields, whose changes save once they lose the focus, not at
	// each key.
	var fields []ui.Element
	field := func(e ui.Element) {
		fields = append(fields, e)
	}
	section(locales.GeneralTitle(), a.loginError, func() {
		row(locales.LanguageLabel(), "", a.languageSelect)
		row(locales.OpenAtLoginLabel(), locales.OpenAtLoginHelp(), func() {
			ui.Switch(a.openAtLogin, "").Label(locales.OpenAtLoginLabel()).OnChange(func() {
				a.setOpenAtLogin(a.openAtLogin.Peek())
			})
		})
		ui.Show(a.loginNeedsApproval, func() {
			ui.Column().Key("login-approval").Style(fillWidth, rowCollapse).Children(func() {
				row(locales.LoginItemsApproval(), "", func() {
					ui.Button(locales.OpenLoginItems()).OnClick(openLoginItems)
				})
			})
		})
	})
	a.updatesSection()
	section(locales.MqttConnectionTitle(), locales.MqttConnectionDescription(), func() {
		row(locales.ReportingLabel(), locales.ReportingHelp(), func() {
			ui.Switch(d.reporting, "").Label(locales.ReportingLabel())
		})
		row(locales.HostLabel(), "", func() {
			field(ui.TextInput(d.host).Placeholder("homeassistant.local").Style(fieldStyle))
		})
		row(locales.PortLabel(), "", func() {
			field(ui.NumberInput(d.port, 1, 65535, 1).Style(fieldStyle))
		})
		row(locales.TlsLabel(), locales.TlsHelp(), func() {
			ui.Switch(d.tls, "").Label(locales.TlsLabel()).OnChange(func() {
				// The port follows TLS while it is MQTT's own.
				switch port := d.port.Peek(); {
				case d.tls.Peek() && port == 1883:
					d.port.Set(8883)
				case !d.tls.Peek() && port == 8883:
					d.port.Set(1883)
				}
			})
		})
		row(locales.UsernameLabel(), "", func() {
			field(ui.TextInput(d.username).Placeholder(locales.OptionalPlaceholder()).Style(fieldStyle))
		})
		row(locales.PasswordLabel(), "", func() {
			field(ui.TextInput(d.password).Password(true).Placeholder(locales.OptionalPlaceholder()).Style(fieldStyle))
		})
		a.testRow()
	})
	section(locales.HomeAssistantSettingsTitle(), locales.HomeAssistantSettingsDescription(), func() {
		row(locales.DiscoveryLabel(), "", func() {
			field(ui.TextInput(d.discovery).Placeholder("homeassistant").Style(fieldStyle))
		})
		row(locales.BaseTopicLabel(), "", func() {
			field(ui.TextInput(d.baseTopic).Placeholder("mac2mqtt/my-mac").Style(fieldStyle))
		})
		row(locales.DeviceLabel(), "", func() {
			field(ui.TextInput(d.deviceName).Style(fieldStyle))
		})
		row(locales.IntervalLabel(), locales.IntervalHelp(), func() {
			field(ui.NumberInput(d.interval, 5, 3600, 5).Style(fieldStyle))
		})
	})
	a.unlockSection()
	section(locales.Advanced(), locales.IdentityRetentionDescription(), func() {
		row(locales.ClientIDLabel(), locales.ClientIDHelp(), func() {
			field(ui.TextInput(d.clientID).Style(fieldStyle))
		})
		row(locales.RetainStateLabel(), locales.RetainStateHelp(), func() {
			ui.Switch(d.retain, "").Label(locales.RetainStateLabel())
		})
		ui.Show(d.tls, func() {
			ui.Column().Key("skip-verify").Style(fillWidth, rowCollapse).Children(func() {
				row(locales.SkipVerifyLabel(), locales.SkipVerifyHelp(), func() {
					ui.Switch(d.skipVerify, "").Label(locales.SkipVerifyLabel())
				})
			})
		})
		ui.Row().Style(fillWidth, s.Padding(10, 14), s.Gap(8)).Children(func() {
			ui.Button(locales.UseHostnameDefaults()).OnClick(func() {
				name := config.Default().HomeAssistant.DeviceName
				d.deviceName.Set(name)
				d.clientID.Set("mac2mqtt-" + config.SanitizeID(name))
				d.baseTopic.Set("mac2mqtt/" + config.SanitizeID(name))
			})
			ui.Spacer()
			ui.Button(locales.OpenConfigFolder()).OnClick(func() { mygo.Shell.ShowItemInFolder(a.cfgPath) })
		})
	})
	// What saving says: why it could not, or that it needs no button.
	failed := func() bool { return a.settingsError.Get() != "" }
	ui.Text(func() string {
		if failed() {
			return a.settingsError.Get()
		}
		return locales.AutosaveNote()
	}).Style(caption, s.Padding(0, 12), s.When(failed, danger)).ContentTransition(crossfade)

	// Whether a field is being edited, which holds autosaving back; none
	// is once the page goes.
	ui.Watch(func() bool {
		for _, f := range fields {
			if f.Focused() || f.FocusWithin() {
				return true
			}
		}
		return false
	}, func(on, _ bool) { a.editing.Set(on) })
	ui.OnCleanup(func() { a.editing.Set(false) })
}

// autosaving saves the settings as they change, once no field of Settings
// is being edited: as a field loses the focus, at once for a switch, or as
// the page goes. It is made with the window, not the page.
func (a *app) autosaving() {
	ui.WatchFunc(func() pendingSave {
		return pendingSave{a.pendingDraft(), a.editing.Get()}
	}, func(_, _ pendingSave) { a.autosave() }, samePendingSave)
}

// updatesSection shows the updater's preferences, and checks on demand.
func (a *app) updatesSection() {
	footer := ""
	if !mygo.Updater.Enabled() {
		footer = locales.UpdatesUnavailable()
	}
	section(locales.UpdatesTitle(), footer, func() {
		row(locales.AutomaticChecksLabel(), locales.AutomaticChecksHelp(), func() {
			ui.Switch(a.autoUpdateChecks, "").Label(locales.AutomaticChecksLabel()).OnChange(func() {
				updater.SetAutomaticChecks(a.autoUpdateChecks.Peek())
			})
		})
		row(locales.AutomaticDownloadsLabel(), locales.AutomaticDownloadsHelp(), func() {
			ui.Switch(a.autoUpdateDownloads, "").Label(locales.AutomaticDownloadsLabel()).OnChange(func() {
				updater.SetAutomaticDownloads(a.autoUpdateDownloads.Peek())
			})
		})
		now := ticking(30 * time.Second)
		last := func() string {
			if v := a.availableUpdate.Get(); v != "" {
				return locales.UpdateAvailable(v)
			}
			if at := a.lastUpdateCheck.Get(); !at.IsZero() {
				return locales.LastChecked(sinceText(at, now.Get()))
			}
			return locales.NeverChecked()
		}
		row(locales.VersionLabel(a.version), last, func() {
			ui.DynamicOn(a.availableUpdate.Get, func(v string) {
				if v != "" {
					ui.PrimaryButton(locales.MenuUpdateTo(v)).OnClick(updater.CheckForUpdates)
				} else {
					ui.Button(locales.CheckForUpdates()).OnClick(updater.CheckForUpdates)
				}
			})
		})
	})
}

// settingsDirty reports whether the settings differ from what is saved.
func (a *app) settingsDirty() bool {
	return !reflect.DeepEqual(a.pendingDraft(), a.cfg.Get())
}

// pendingDraft is the settings as edited. Read in a binding, it follows
// them.
func (a *app) pendingDraft() config.Config {
	return a.draft.over(a.cfg.Get())
}

var (
	selectTrigger = s.Of(s.Width(fieldWidth), s.Padding(5, 10), s.Radius(7), s.Background(fillColor), s.Gap(6), s.Align(s.Center))
	selectPanel   = s.Of(s.Padding(4), s.Radius(10), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.16)}))
	selectOption = s.Of(s.Padding(6, 10), s.Radius(6),
		s.Focused(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText)))
)

func (a *app) languageSelect() {
	selected := a.draft.language
	sel := ui.SelectBase(selected)
	sel.Trigger.Label(locales.LanguageLabel()).Style(selectTrigger).Children(func() {
		ui.Text(func() string { return languageDisplay(selected.Get()) }).Style(s.FontSize(13), s.Grow(1))
		ui.Icon(iconChevron).Style(s.FontSize(12), muted)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(selectPanel)
		for _, tag := range []string{"", "en", "zh-Hans", "zh-Hant"} {
			sel.Item(tag).Label(languageDisplay(tag)).Style(selectOption).Children(func() {
				ui.Text(languageDisplay(tag))
			})
		}
	})
	// A language chosen applies at once, and saves.
	ui.Watch(selected.Get, func(tag, _ string) {
		if tag != a.cfg.Peek().UI.Language {
			a.changeLanguage(tag)
		}
	})
}

func languageDisplay(tag string) string {
	switch tag {
	case "en":
		return locales.LanguageEnglish()
	case "zh-Hans":
		return locales.LanguageSimplifiedChinese()
	case "zh-Hant":
		return locales.LanguageTraditionalChinese()
	default:
		return locales.LanguageFollowSystem()
	}
}

// setLocale is the app's language's setter, which tests watch.
var setLocale = mygo.App.SetLocale

func (a *app) changeLanguage(tag string) {
	a.editConfig(func(c *config.Config) { c.UI.Language = tag })
	a.draft.language.Set(tag)
	a.saveConfig()
	setLocale(tag)
}

func openLoginItems() {
	mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.LoginItems-Settings.extension")
}

// ticking returns the time, as a signal set again every so often while the
// component lives: what reads it, as how long ago something was, follows.
func ticking(every time.Duration) *ui.Signal[time.Time] {
	now := ui.NewSignal(ui.Current().Now())
	keepTime(now, every)
	return now
}

// keepTime sets now to the time every so often, until what runs it goes
// (a component, or the run of a Watch's apply).
func keepTime(now *ui.Signal[time.Time], every time.Duration) {
	c := ui.Current()
	var cancel func()
	var tick func()
	tick = func() {
		now.Set(c.Now())
		cancel = c.After(every, tick)
	}
	cancel = c.After(every, tick)
	ui.OnCleanup(func() { cancel() })
}

// sinceText writes how long ago then was, in the app's language: "now",
// "5 minutes ago", "yesterday", "3 days ago".
func sinceText(then, now time.Time) string {
	d := now.Sub(then)
	value, unit := -d.Minutes(), i18n.RelativeMinute
	switch {
	case d < time.Minute:
		value, unit = 0, i18n.RelativeSecond
	case d >= 24*time.Hour:
		value, unit = -d.Hours()/24, i18n.RelativeDay
	case d >= time.Hour:
		value, unit = -d.Hours(), i18n.RelativeHour
	}
	return i18n.FormatRelativeTime(i18n.Locale(), math.Trunc(value), unit, i18n.RelativeTimeOptions{Auto: true})
}

// testRow tries the settings as edited, beside the reporting connection,
// and says how it went.
func (a *app) testRow() {
	ui.Row().Style(rowStyle).Children(func() {
		ui.Column().Style(rowTitles).Children(func() {
			ui.Text(locales.TestConnectionTitle()).Style(s.FontSize(13))
			ui.Text(func() string {
				if r := a.testResult.Get(); r != "" {
					return r
				}
				return locales.TestConnectionHelp()
			}).Style(caption, s.When(func() bool { return a.testResult.Get() != "" && a.testFailed.Get() }, danger)).ContentTransition(crossfade)
		})
		ui.Button(func() string {
			if a.testing.Get() {
				return locales.Testing()
			}
			return locales.TestConnection()
		}).Disabled(func() bool {
			return a.testing.Get() || strings.TrimSpace(a.draft.host.Get()) == ""
		}).OnClick(a.testConnection)
	})
}

// unlockSection sets up remote unlocking: the switch, the permission to
// type, and the login password and the PIN, which go to the Keychain.
func (a *app) unlockSection() {
	d := a.draft
	help := func() string {
		if d.remoteUnlock.Get() && !a.unlockReady() {
			if !d.requirePIN.Get() {
				return locales.UnlockNotReadyWithoutPIN()
			}
			return locales.UnlockNotReady()
		}
		return locales.UnlockHelp()
	}
	// macOS asks the user to let the app type in System Settings: what it
	// says is read again as the window comes back to the front.
	active := ui.Current().WindowActive()
	keyAccess := func() bool {
		active.Get()
		return system.KeyAccess()
	}
	placeholder := func(stored *ui.Signal[bool]) func() string {
		return func() string {
			if stored.Get() {
				return locales.UnlockStored()
			}
			return locales.UnlockRequired()
		}
	}
	section(locales.UnlockTitle(), locales.UnlockDescription(), func() {
		row(locales.UnlockLabel(), help, func() {
			ui.Switch(d.remoteUnlock, "").Label(locales.UnlockLabel())
		})
		ui.Show(d.remoteUnlock, func() {
			ui.Column().Key("unlock-setup").Style(fillWidth, s.Gap(1), rowCollapse).Dividers(s.Rule{Width: 1, Color: separator}).Children(func() {
				ui.DynamicOn(keyAccess, func(granted bool) {
					if granted {
						row(locales.KeyAccessLabel(), locales.KeyAccessGranted(), nil)
						return
					}
					row(locales.KeyAccessLabel(), locales.KeyAccessMissing(), func() {
						ui.Button(locales.AllowKeyAccess()).OnClick(requestKeyAccess)
					})
				})
				row(locales.LoginPasswordLabel(), locales.LoginPasswordHelp(), func() {
					ui.TextInput(a.unlockPassword).Password(true).Placeholder(placeholder(a.unlockHasPassword)).Style(fieldStyle)
				})
				row(locales.RequirePINLabel(), func() string {
					if !d.requirePIN.Get() {
						return locales.RequirePINOffHelp()
					}
					return locales.RequirePINHelp()
				}, func() {
					// Home Assistant shows the lock with a keypad, or without.
					ui.Switch(d.requirePIN, "").Label(locales.RequirePINLabel())
				})
				ui.Show(d.requirePIN, func() {
					ui.Column().Key("unlock-pin").Style(fillWidth, rowCollapse).Children(func() {
						row(locales.UnlockPINLabel(), locales.UnlockPINHelp(), func() {
							ui.TextInput(a.unlockPIN).Password(true).Placeholder(placeholder(a.unlockHasPIN)).Style(fieldStyle)
						})
					})
				})
				a.unlockActions()
			})
		})
	})
}

// unlockActions says how unlocking went, and saves or forgets what it
// needs.
func (a *app) unlockActions() {
	last := a.unlockLast
	now := ticking(30 * time.Second)
	ui.Row().Style(rowStyle, s.Gap(8)).Children(func() {
		ui.Text(func() string {
			if note := a.unlockNote.Get(); note != "" {
				return note
			}
			if l := last.Get(); !l.at.IsZero() {
				return locales.UnlockLastAttempt(sinceText(l.at, now.Get()), l.result)
			}
			return ""
		}).Style(caption, flexible, s.When(func() bool {
			if a.unlockNote.Get() != "" {
				return a.unlockFailed.Get()
			}
			return last.Get().failed
		}, danger)).ContentTransition(crossfade)
		ui.Show(func() bool { return a.unlockHasPassword.Get() || a.unlockHasPIN.Get() }, func() {
			ui.Button(locales.ForgetUnlock()).Disabled(a.unlockSaving).OnClick(a.forgetUnlock)
		})
		// What is missing must be typed; what is stored may change alone.
		typed := func() bool {
			password, pin := a.unlockPassword.Get(), a.unlockPIN.Get()
			requirePIN := a.draft.requirePIN.Get()
			if !requirePIN {
				pin = ""
			}
			needPassword := !a.unlockHasPassword.Get()
			needPIN := requirePIN && !a.unlockHasPIN.Get()
			return (password != "" || pin != "") && (!needPassword || password != "") && (!needPIN || pin != "")
		}
		ui.PrimaryButton(locales.SaveUnlock()).Disabled(func() bool { return a.unlockSaving.Get() || !typed() }).OnClick(a.saveUnlock)
	})
}
