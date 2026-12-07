---
name: mygo-maintenance
description: Maintain Go applications using github.com/egoist/mygo 1.x, including UI changes, crash fixes, and dependency upgrades. Apply MyGo's signal model, threading, and testing practices.
---

# MyGo app maintenance

Check the app's pinned MyGo version and existing conventions before changing APIs. Locate its source with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`; read `ui/doc.go`, `docs/ui/` and relevant implementation comments. Read `docs/ui/migration.md` only for major-version upgrades. Confirm API availability against the pinned source.

The native UI rules below apply where the app uses package `ui`; preserve a web app's frontend and typed Go/TypeScript bindings.

## The view runs once

- A view is a `func()` that runs once per mount: it builds elements and wires them to state. `ui.Current()` returns the window's `*ui.Context` inside it. What changes later is a property bound to a signal, a memo or a `func() T` reading them; only that binding runs again.
- A value read in a component's body (`x.Get()` outside a binding) is read once and never updates. Pass the signal or a function: `ui.Text(func() string { return a.cfg.Get().Name })`, `s.When(func() bool {...}, attrs)`, `s.Width(func() s.Length {...})`, `.Disabled(func() bool {...})`, `ui.Icon(func() *ui.SVG {...})`.
- Structure that changes goes through control flow: `ui.Show(cond, then, else)`, `ui.For(items, key, row)` for keyed lists, `ui.DynamicOn(key, fn)` to rebuild only when a comparable key changes. A `For` row is remade when its item changes: key rows by identity and give them a memo of their data, so content transitions keep playing.
- Styles are attribute bundles made once: `s.Of(...)` package-level vars, `s.Palette.X` theme tokens and `s.LightDark(light, dark)` for colors. Text wraps by default; `s.Wrap` is flex-wrap. Use `s.SingleLine(true)`/`s.Ellipsis("…")`/`s.MaxLines(n)` to cut text.
- Motion is style: `ui.Animate(&ui.Transition{...})` with `s.Enter`/`s.Exit` (`s.Collapse(true)` for rows pushing others), `Match` for shared elements, and `.ContentTransition(ui.ContentTransition{...})` for text, icons and numbers. Keep them in `motion.go`.

## State

- App state lives in signals on the app struct, which outlive windows: whole values (`ui.NewSignalFunc(v, nil)` for structs that are not comparable or should notify on every Set), and one signal per edited field where an input needs `*ui.Signal[T]`. Write signals on the main thread only.
- Derive with `ui.NewMemo`/`ui.NewMemoFunc(fn, eq)`. Follow values with `ui.Watch`/`ui.WatchFunc(compute, apply, eq)`: compute only reads; apply runs untracked, may write signals and runs once at mount too. `ui.Effect` must not write signals. Use `Peek` for reads that must not subscribe (handlers, tray menus, background code).
- `.OnChange` on inputs fires only for user edits; `.Focused()`/`.FocusWithin()` are reactive bool reads usable in a Watch.
- Timers inside a view: `c.After(d, fn)` returns a cancel function; register it with `ui.OnCleanup` in the Watch's apply that started it.

## Work and threading

- Keep slow I/O off the UI thread. Background goroutines get copies (`Peek`) and post results through the app's `ui(fn)` queue, which runs them in `Window.Update` (batched, as a handler) or directly when no window is open. `Invalidate` only repaints.
- Trigger external side effects from handlers or a Watch's apply, never from a binding or a memo.

## Verification

- Reproduce UI failures with `ui.NewTester(view, w, h)`. The clock starts at `time.Unix(1_000_000, 0)`; use `tt.Advance` for timers and transitions, `tt.FrameRequested()` for idle checks, `tt.SetLocale(tag)` for language changes (reset with `SetLocale("")`, it outlives the Tester).
- `reactive_test.go` mounts a view, changes state under it, and wants the window equal to a view mounted in the new state, with `tt.Untracked()`, `StaticEffects()`, `OwnedWrites()` and `StoreWrites()` empty. Add a case when a page shows new state.
- Run `go tool mygo vet .`, `CGO_ENABLED=0 go test ./...` and `-race` when changing shared state. `MAC2MQTT_SNAPSHOTS=<dir> go test -run TestSnapshots .` renders each page, light and dark, to compare layout.
- For upgrades, preview with `go tool mygo migrate-ui .`, apply with `-write`, then rewrite what it marks `TODO(mygo …)` by hand. Verify affected API/lifecycle assumptions against the new pinned source. Report remaining platform-specific verification limits.
