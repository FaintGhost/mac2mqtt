package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The app's motion: few things move, quickly, and only to show where
// something went or that it changed. While the desktop asks for less
// motion, ui shows them in place and only fades.
//
// Each is a bundle of style attributes, made once: a transition, and
// where what comes and goes comes from and goes to.
var (
	// easeOut settles fast and long, for what the user asked for.
	easeOut = ui.CubicBezier(0.23, 1, 0.32, 1)

	// navSelection slides the sidebar's selection from the item chosen
	// before to the one chosen now: one selection, its box matched from
	// item to item.
	navSelection = ui.Animate(&ui.Transition{
		Match:     navMatch{},
		Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond}},
	})

	// pageEnter brings a page's content in as its tab is chosen: rising a
	// little as it fades in. The page before goes at once, so that two
	// pages of glass never show together.
	pageEnter = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: easeOut},
			Colors:    true, Opacity: true, Pose: true,
		}),
		s.Enter(s.Opacity(0), s.Y(8)),
	)

	// appear brings in and out what comes and goes in place, as the header's
	// buttons and the Live mark.
	appear = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 180 * time.Millisecond, Ease: easeOut},
			ExitDuration: 120 * time.Millisecond,
			Opacity:      true, Pose: true,
		}),
		s.Enter(s.Opacity(0), s.Scale(0.96)),
		s.Exit(s.Opacity(0), s.Scale(0.96)),
	)

	// rowCollapse opens and closes a row that comes and goes in a list; the
	// rows after it follow its height.
	rowCollapse = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: easeOut},
			Opacity:   true,
		}),
		s.Enter(s.Opacity(0), s.Collapse(true)),
		s.Exit(s.Opacity(0), s.Collapse(true)),
	)

	// colorChange changes a color, as a badge's from awake to asleep.
	colorChange = ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: 240 * time.Millisecond}})

	// crossfade changes a text or an icon in place; rolling changes the
	// digits of a number that changed, those that stay staying.
	crossfade = ui.ContentTransition{Animation: ui.Animation{Duration: 160 * time.Millisecond, Ease: easeOut}}
	rolling   = ui.ContentTransition{Numeric: true, Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond}}}
)

// navMatch is the identity of the sidebar's selection, which moves from
// item to item.
type navMatch struct{}
