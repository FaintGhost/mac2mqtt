package main

import (
	"net"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/service"
	"mac2mqtt/locales"
)

// The pages of the window, in the sidebar's order.
const (
	tabOverview = iota
	tabEntities
	tabSettings
	tabAbout
)

const (
	sidebarWidth = 212
	// The sidebar nests in the window's corners on macOS 26 (16): its
	// radius is theirs less the space between. Nothing inside it sits in
	// its corners, so its items keep room around them, and their own
	// radius, with no corner to match.
	windowRadius   = 16
	sidebarInset   = 6
	sidebarRadius  = windowRadius - sidebarInset // 10
	sidebarPadding = 10
	itemRadius     = 8
	headerHeight   = 52
	// Content scrolls below the header and fades out over fade at the
	// scroll's top edge.
	fade = 18
)

// The window's colors, each the pair of its light and dark looks, which
// the theme resolves as it paints: a canvas, and grouped content on it,
// as System Settings draws them.
var (
	canvas     = s.LightDark(s.Hex("#f2f2f5"), s.Hex("#1c1c1e"))                         // the window
	groupFace  = s.LightDark(s.RGB(255, 255, 255), s.Hex("#2a2a2d"))                     // inset groups of rows, tiles and cards
	separator  = s.LightDark(s.RGBA(0, 0, 0, 0.07), s.RGBA(255, 255, 255, 0.07))         // between the rows of a group
	fillColor  = s.LightDark(s.RGBA(0, 0, 0, 0.05), s.RGBA(255, 255, 255, 0.09))         // tracks, hovered and selected rows
	selection  = s.LightDark(s.RGBA(0, 0, 0, 0.07), s.RGBA(255, 255, 255, 0.12))         // the chosen page in the sidebar
	wash       = s.LightDark(s.Hex("#8aa4c4").Alpha(0.18), s.Hex("#5b6b85").Alpha(0.20)) // what the sidebar's glass shows: a cool tint, near the canvas
	ring       = s.LightDark(s.RGBA(0, 0, 0, 0.05), s.RGBA(255, 255, 255, 0.06))         // the edge of a group, a hairline
	positive   = s.LightDark(s.Hex("#317a45"), s.Hex("#89d298"))                         // text and dots saying all is well, as "Live"
	positiveBg = s.LightDark(s.Hex("#e3f6e6"), s.Hex("#1f3a25"))
	white      = s.RGB(255, 255, 255)
)

// The tints of badges, dots and states: macOS's system hues at one bright
// lightness and one vividness (OKLCH 0.72, 0.15), so that none shouts over
// the others.
var (
	colorGreen  = s.Hex("#5fbc76")
	colorOrange = s.Hex("#e08f40")
	colorRed    = s.Hex("#f47c70")
	colorGray   = s.Hex("#a0a5ae")
	colorBlue   = s.Hex("#52a9fe")
	colorPurple = s.Hex("#bb8aef")
	colorPink   = s.Hex("#f07998")
	colorTeal   = s.Hex("#1db8ce")
	colorIndigo = s.Hex("#9499fd")
)

// Styles the views share, made once.
var (
	fill      = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	fillWidth = s.Width(s.Fill)
	centered  = s.Of(s.Align(s.Center), s.Justify(s.Center))
	// cover lies over the whole of its parent.
	cover = s.Of(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0))
	// flexible takes what room is left in a row, and gives it up first.
	flexible = s.Of(s.Grow(1), s.Shrink(1), s.MinWidth(0))
	muted    = s.TextColor(s.Palette.TextMuted)
	caption  = s.Of(s.FontSize(11), muted)
	// cut keeps a text on one line, ending it with an ellipsis.
	cut = s.Of(s.SingleLine(true), s.Ellipsis("…"))
)

// dot is a round mark size wide.
func dot(size float32) s.Attr {
	return s.Of(s.Width(size), s.Height(size), s.Radius(size/2))
}

// view draws the window: pages on a canvas, beside a sidebar of glass
// floating over it, as macOS 26 draws a window's sidebar. It runs once,
// as the window opens: what changes, the elements follow.
func (a *app) view() {
	ui.Current().Root().Style(s.Background(canvas))
	a.autosaving()
	ui.Box().Style(fill).Children(func() {
		backdrop()
		ui.Box().Style(cover, s.Left(sidebarWidth+sidebarInset)).Children(a.pages)
		a.sidebar()
	})
}

func (a *app) sidebar() {
	bar := ui.Current().TitleBar()
	ui.Column().Style(s.Position(s.Absolute), s.Left(sidebarInset), s.Top(sidebarInset), s.Bottom(sidebarInset), s.Width(sidebarWidth-sidebarInset),
		s.Radius(sidebarRadius), s.Gap(2), s.PaddingX(sidebarPadding), s.PaddingBottom(sidebarPadding),
		s.PaddingTop(func() float32 { return sidebarTop(bar.Get()) })).Material(glass.Glass{}).Children(func() {
		// Under the traffic lights the sidebar drags the window.
		ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0),
			s.Height(func() float32 { return max(bar.Get().Height, 20) })).DragWindow()
		ui.Row().Style(s.Padding(0, 8, 14), s.Gap(9), s.Align(s.Center)).Children(func() {
			if appIcon != nil {
				ui.Image(appIcon).Style(s.Width(30), s.Height(30))
			}
			ui.Column().Style(s.Gap(1)).Children(func() {
				ui.Text(locales.AppName()).Style(s.FontSize(13), s.FontWeight(650))
				ui.Text(locales.AppTagline()).Style(s.FontSize(11), muted)
			})
		})
		a.navItem(iconOverview, locales.NavOverview(), tabOverview)
		a.navItem(iconEntities, locales.NavEntities(), tabEntities)
		a.navItem(iconSettings, locales.NavSettings(), tabSettings)
		a.navItem(iconAbout, locales.NavAbout(), tabAbout)
		ui.Spacer()
		a.sidebarStatus()
	})
}

var (
	navItemStyle = s.Of(fillWidth, s.Padding(6, 8), s.Radius(itemRadius), s.Gap(9), s.Align(s.Center), s.Justify(s.Start),
		s.TextColor(s.Palette.Text), colorChange)
	navItemIdle = s.Hover(s.Background(fillColor))
	navMark     = s.Of(s.FontSize(15), muted)
	navMarkOn   = s.TextColor(s.Palette.Accent)
)

func (a *app) navItem(glyph *ui.SVG, label string, tab int) {
	selected := func() bool { return a.tab.Get() == tab }
	ui.ButtonBase().Key(tab).Label(label).Style(navItemStyle, s.When(func() bool { return !selected() }, navItemIdle)).Children(func() {
		// One selection, which slides from the item chosen before.
		ui.Show(selected, func() {
			ui.Box().Style(cover, s.Radius(itemRadius), s.Background(selection), navSelection).PassThrough(true)
		})
		ui.Icon(glyph).Style(navMark, s.When(selected, navMarkOn)).ContentTransition(crossfade)
		ui.Text(label).Style(s.FontSize(13), s.When(selected, s.FontWeight(600)))
	}).OnClick(func() { a.tab.Set(tab) })
}

func (a *app) sidebarStatus() {
	st := a.statusMemo()
	// Text on the glass, under a hairline, not a card: a card in the
	// sidebar's bottom corners would need their radius less the padding.
	ui.Row().Style(fillWidth, s.Padding(0, 8, 8)).Children(func() {
		ui.Box().Style(s.Grow(1), s.Height(1), s.Background(separator))
	})
	ui.Column().Style(fillWidth, s.Padding(2, 8, 4), s.Gap(3)).Children(func() {
		ui.Row().Style(s.Gap(7), s.Align(s.Center)).Children(func() {
			ui.Box().Style(dot(8), s.Background(func() s.Color { return st.Get().color }), colorChange)
			ui.Text(func() string { return st.Get().label }).Style(s.FontSize(12), s.FontWeight(600))
		})
		ui.Text(func() string {
			cfg := a.cfg.Get()
			if strings.TrimSpace(cfg.Broker.Host) == "" {
				return locales.NoBrokerConfigured()
			}
			return cfg.BrokerAddress()
		}).Style(caption, cut)
	})
}

// sidebarTop is where the sidebar's content starts, just under the
// traffic lights, so that the app's name sits close to them; brandCenter
// is the middle of the app's icon there, which the pages' titles line up
// with.
func sidebarTop(bar ui.TitleBar) float32 { return max(bar.Height, 20) - 6 }

func brandCenter(bar ui.TitleBar) float32 { return sidebarInset + sidebarTop(bar) + 15 }

// headerTop is where the pages' header starts: level with the sidebar's
// name, its title centered on the app's icon there, not up among the
// traffic lights.
func headerTop(bar ui.TitleBar) float32 { return brandCenter(bar) - headerHeight/2 }

// pageTitle names a page in its header.
func pageTitle(tab int) string {
	switch tab {
	case tabEntities:
		return locales.PageEntitiesTitle()
	case tabSettings:
		return locales.PageSettingsTitle()
	case tabAbout:
		return locales.PageAboutTitle()
	}
	return locales.PageOverviewTitle()
}

// pages lays out the pages: the chosen one's content scrolling under a
// header that floats over it, with the page's title and actions on glass.
// The header stays as pages change, its title crossfading; the content is
// each page's own, made as its tab is chosen.
func (a *app) pages() {
	bar := ui.Current().TitleBar()
	top := func() float32 { return headerTop(bar.Get()) }
	ui.DynamicOn(a.tab.Get, func(tab int) {
		// Content scrolls below the header, not under it, and fades out at
		// the scroll's top edge, where content at rest does not reach:
		// nothing covers the canvas's light behind the header, so it shows
		// it as the rest of the window does.
		scroll := ui.ScrollView().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0),
			s.Top(func() float32 { return top() + headerHeight - fade + 6 }),
			s.Padding(fade, 24, 24, 16), s.Gap(20), pageEnter).ScrollbarInsets(s.Edges{Top: fade, Right: 2})
		scroll.Children(func() {
			switch tab {
			case tabEntities:
				a.entitiesPage()
			case tabSettings:
				a.settingsPage()
			case tabAbout:
				a.aboutPage()
			default:
				a.overviewPage()
			}
		})
		// The fade is as long at any height: its end, a fraction of the
		// scroll's height, follows the window as it resizes.
		size := scroll.Size()
		ui.Effect(func() {
			if h := size.Get().Height; h > fade {
				scroll.Mask(ui.Mask{Image: ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
					{Color: s.Transparent, At: 0}, {Color: s.RGB(0, 0, 0), At: fade / h},
				}}})
			}
		})
	})
	// Above the header, the window drags as the title bar does.
	ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(top)).DragWindow()
	ui.Row().Style(s.Position(s.Absolute), s.Top(top), s.Left(0), s.Right(0), s.Height(headerHeight),
		s.Padding(0, 20, 0, 16), s.Gap(8), s.Align(s.Center)).DragWindow().Children(func() {
		ui.Text(func() string { return pageTitle(a.tab.Get()) }).
			Style(s.FontSize(20), s.FontWeight(700), s.Grow(1), s.SingleLine(true)).ContentTransition(crossfade)
		// Overview's actions, once there is a broker to act on.
		ui.Show(func() bool { return a.tab.Get() == tabOverview && a.configured() }, func() {
			ui.Row().Key("actions").Style(s.Gap(8), s.Align(s.Center), appear).Children(a.overviewActions)
		})
	})
}

// configured reports whether a broker is set. Read in a binding, it
// follows the configuration.
func (a *app) configured() bool {
	return strings.TrimSpace(a.cfg.Get().Broker.Host) != ""
}

// glassButton is a capsule of glass holding an icon and a label, the
// buttons of a macOS 26 toolbar; prominent tints it with the accent.
func glassButton(glyph *ui.SVG, label string, prominent bool) ui.Element {
	g := glass.Glass{Interactive: true}
	text := s.Palette.Text
	if prominent {
		g.Tint = s.Palette.Accent
		text = s.Palette.AccentText
	}
	return ui.ButtonBase().Key(label).Label(label).Style(s.Padding(6, 12), s.Radius(16), s.Gap(6), s.Align(s.Center), s.TextColor(text)).
		Material(g).Children(func() {
		if glyph != nil {
			ui.Icon(glyph).Style(s.FontSize(13))
		}
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(600), s.SingleLine(true))
	})
}

// sectionTitle names a section over its group, perhaps after a small
// icon in the section's tint.
func sectionTitle(glyph *ui.SVG, tint s.Color, title string) {
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(0, 12)).Children(func() {
		if glyph != nil {
			ui.Icon(glyph).Style(s.FontSize(13), s.TextColor(tint))
		}
		ui.Text(title).Style(s.FontSize(12), s.FontWeight(600), muted)
	})
}

// backdrop draws what is behind everything, filling its parent as large as
// the window: the canvas, the tint the sidebar's glass shows, and the light
// the pages' glass bends.
func backdrop() {
	ui.Box().Style(cover, s.Background(canvas)).PassThrough(true)
	ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(sidebarWidth+24),
		ui.GradientFill(ui.LinearGradient{From: wash, To: wash.Alpha(0), Angle: 90, Start: 0.5, End: 1})).PassThrough(true)
	ambient()
}

// ambient lays soft blue light on the canvas behind the pages, for their
// glass to bend: without color under it, glass on a flat canvas shows
// nothing of itself. Blues of one family, the accent's: light from the top
// right, and a deeper indigo low on the left, a little stronger in the
// dark.
func ambient() {
	glow := func(color s.Color, x, y float32, radius float32) {
		light := s.LightDark(color.Alpha(0.20), color.Alpha(0.26))
		ui.Box().Style(cover, ui.GradientFill(ui.RadialGradient{
			Stops:  []ui.GradientStop{{Color: light, At: 0}, {Color: light.Alpha(0), At: 1}},
			Center: ui.Point{X: x, Y: y}, Radius: radius, Oklab: true,
		})).PassThrough(true)
	}
	glow(s.Hex("#3d7bf2"), 0.85, 0.12, 420)
	glow(s.Hex("#5a62e0"), 0.15, 0.90, 400)
}

// glassCard is a card of glass over the canvas's light, for what heads a
// page: what is happening now.
func glassCard() ui.Element {
	return ui.Column().Style(fillWidth, s.Radius(16)).Material(glass.Glass{Clarity: 0.3})
}

// section is a titled group of rows, as System Settings lists settings.
// Its footer, a string or a function of one, may change.
func section[V ui.StringValue](title string, footer V, rows func()) {
	ui.Column().Style(fillWidth, s.Gap(6)).Children(func() {
		if title != "" {
			sectionTitle(nil, s.Transparent, title)
		}
		group().Style(s.Gap(1)).Dividers(s.Rule{Width: 1, Color: separator}).Children(rows)
		ui.Text(footer).Style(caption, s.Padding(0, 12)).Hidden(func() bool { return textOf(footer) == "" })
	})
}

// textOf reads a string, or a function of one.
func textOf[V ui.StringValue](v V) string {
	switch v := any(v).(type) {
	case string:
		return v
	case func() string:
		return v()
	case *ui.Signal[string]:
		return v.Get()
	case *ui.Memo[string]:
		return v.Get()
	}
	return ""
}

// group is the rounded face that rows and cards sit on, across the page.
func group() ui.Element {
	return card().Style(fillWidth)
}

var cardStyle = s.Of(s.Radius(14), s.Background(groupFace), s.BorderWidth(1), s.BorderColor(ring),
	s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.04)}))

// card is the rounded face alone, sized by its parent, as a grid's cell.
func card() ui.Element {
	return ui.Column().Style(cardStyle)
}

var (
	rowStyle  = s.Of(fillWidth, s.MinHeight(44), s.Padding(8, 14), s.Gap(12), s.Align(s.Center))
	rowTitles = s.Of(flexible, s.Gap(2))
)

// row is a row of a section: a title, perhaps a line under it, and a
// control at its end. The line, a string or a function of one, may change.
func row[V ui.StringValue](title string, subtitle V, control func()) {
	ui.Row().Style(rowStyle).Children(func() {
		ui.Column().Style(rowTitles).Children(func() {
			ui.Text(title).Style(s.FontSize(13))
			ui.Text(subtitle).Style(caption).Hidden(func() bool { return textOf(subtitle) == "" })
		})
		if control != nil {
			control()
		}
	})
}

// valueRow is a row showing a value, which may change, at its end.
func valueRow[V ui.StringValue](title string, value V, mono bool) {
	row(title, "", func() {
		v := ui.Text(value).Style(s.FontSize(12), muted, cut, s.Shrink(1), s.MinWidth(0))
		if mono {
			v.Style(s.Font("Menlo"), s.FontSize(11))
		}
	})
}

// badge is an icon on a flat rounded square, as System Settings marks its
// rows; solid fills it with the tint and draws the icon white. The tint
// and the icon, values or functions of them, may change.
func badge[T s.ColorValue, G ui.SVGValue](glyph G, tint T, size float32, solid bool) {
	b := ui.Box().Style(s.Width(size), s.Height(size), s.Radius(size*0.26), centered, colorChange)
	color := s.TextColor(tint)
	if solid {
		b.Style(s.Background(tint))
		color = s.TextColor(white)
	} else {
		b.Style(s.Background(func() s.Color { return colorOf(tint).Alpha(0.15) }))
	}
	b.Children(func() {
		ui.Icon(glyph).Style(s.FontSize(size*0.55), color).ContentTransition(crossfade)
	})
}

// colorOf reads a color, or a function of one.
func colorOf[T s.ColorValue](v T) s.Color {
	switch v := any(v).(type) {
	case s.Color:
		return v
	case func() s.Color:
		return v()
	case *ui.Signal[s.Color]:
		return v.Get()
	case *ui.Memo[s.Color]:
		return v.Get()
	}
	return s.Color{}
}

// pill is a short word on a rounded tint, as "Live" or "Playing".
func pill[V ui.StringValue](label V, text, background s.Color, hasDot bool) {
	ui.Row().Style(s.Gap(5), s.Padding(2, 8), s.Radius(9), s.Align(s.Center), s.Background(background), s.NoShrink(true)).Children(func() {
		if hasDot {
			ui.Box().Style(dot(6), s.Background(text))
		}
		ui.Text(label).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(text), s.SingleLine(true))
	})
}

// statusInfo describes the MQTT connection for the views and the tray.
type statusInfo struct {
	phase    service.Phase
	color    s.Color
	glyph    *ui.SVG
	label    string // short, as in the sidebar
	headline string
	detail   string
	// action, when set, is what the status card offers to do about it.
	actionLabel string
	action      func()
}

// sameStatus reports whether two statuses show the same: the action,
// a function, goes with its label.
func sameStatus(x, y statusInfo) bool {
	return x.phase == y.phase && x.color == y.color && x.glyph == y.glyph && x.label == y.label &&
		x.headline == y.headline && x.detail == y.detail && x.actionLabel == y.actionLabel
}

// statusMemo follows the status, waking what reads it only as it changes.
func (a *app) statusMemo() *ui.Memo[statusInfo] {
	return ui.NewMemoFunc(a.status, sameStatus)
}

// status describes the connection. Read in a binding, it follows the
// configuration and the service's status.
func (a *app) status() statusInfo {
	cfg := a.cfg.Get()
	mqtt := a.mqttStatus.Get()
	phase := mqtt.Phase
	switch {
	case strings.TrimSpace(cfg.Broker.Host) == "":
		return statusInfo{phase: service.PhaseIdle, color: colorGray, glyph: iconBroker, label: locales.StatusNotConfigured(),
			headline: locales.StatusNotConfigured(), detail: locales.NoBrokerConfigured()}
	case cfg.Reporting.Enabled == false:
		return statusInfo{phase: service.PhaseIdle, color: colorGray, glyph: iconPause, label: locales.StatusPaused(),
			headline: locales.PausedTitle(), detail: locales.PausedBody()}
	}
	switch phase {
	case service.PhaseOnline:
		if mqtt.LastError != "" {
			// Connected, but a report did not get through: the next one
			// tries again on the same connection.
			return statusInfo{phase: phase, color: colorOrange, glyph: iconAlert, label: locales.StatusConnected(),
				headline: locales.ReportFailedHeadline(), detail: mqtt.LastError}
		}
		return statusInfo{phase: phase, color: colorGreen, glyph: iconCheck, label: locales.StatusConnected(),
			headline: locales.ReportingToHomeAssistant(), detail: cfg.BrokerAddress()}
	case service.PhaseConnecting:
		return statusInfo{phase: phase, color: colorOrange, glyph: iconBroker, label: locales.StatusConnecting(),
			headline: locales.ConnectingHeadline(), detail: cfg.BrokerAddress()}
	case service.PhaseError:
		if localNetworkBlocked(mqtt.LastError, cfg.Broker.Host) {
			return statusInfo{phase: phase, color: colorOrange, glyph: iconAlert, label: locales.StatusConnectionError(),
				headline: locales.LocalNetworkBlocked(), detail: locales.LocalNetworkBlockedBody(),
				actionLabel: locales.OpenLocalNetworkSettings(), action: openLocalNetworkSettings}
		}
		return statusInfo{phase: phase, color: colorRed, glyph: iconAlert, label: locales.StatusConnectionError(),
			headline: locales.CannotReachBroker(), detail: displayOr(mqtt.LastError, locales.BrokerErrorFallback())}
	default:
		return statusInfo{phase: service.PhaseIdle, color: colorGray, glyph: iconBroker, label: locales.StatusPaused(),
			headline: locales.WaitingToConnect(), detail: locales.WaitingDetail()}
	}
}

// localNetworkBlocked reports whether an error connecting to a broker on
// the local network is macOS's Local Network privacy refusing it: the
// system then answers that there is no route to the host. It asks once,
// and an app whose signature changed, as an update signed ad hoc, is
// refused until allowed again.
func localNetworkBlocked(err, host string) bool {
	if !strings.Contains(err, "no route to host") {
		return false
	}
	host = strings.TrimSpace(host)
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return strings.HasSuffix(host, ".local") || !strings.Contains(host, ".")
}

func openLocalNetworkSettings() {
	mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_LocalNetwork")
}

func displayOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
