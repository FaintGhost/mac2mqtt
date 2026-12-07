package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"mac2mqtt/internal/homeassistant"
	"mac2mqtt/internal/system"
	"mac2mqtt/locales"
)

// The Keychain's keys of what remote unlocking needs.
const (
	secretLoginPassword = "unlock-login-password"
	secretUnlockPIN     = "unlock-pin"
)

const (
	// maxPINFailures wrong PINs in a row stop unlocking for pinLockout,
	// so that a short PIN cannot be guessed by trying them all.
	maxPINFailures = 5
	pinLockout     = 15 * time.Minute
)

var (
	errWrongPIN     = errors.New("the PIN is wrong")
	errPINLockedOut = fmt.Errorf("unlocking is paused after %d wrong PINs", maxPINFailures)
	errNoUnlock     = errors.New("remote unlocking is not set up")
	errInvalidPIN   = errors.New("the PIN must be four digits or more")

	validPIN = regexp.MustCompile(homeassistant.UnlockPINFormat)
)

// secretStore is the Keychain: mygo.Secrets, or a map in tests.
type secretStore interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

// unlocker unlocks the screen for Home Assistant: given the user's PIN, it
// types the login password, both kept in the Keychain.
type unlocker struct {
	secrets secretStore
	// unlock types the password into the lock screen.
	unlock func(ctx context.Context, password string) error
	now    func() time.Time

	mu       sync.Mutex
	failures int
	until    time.Time
}

// stored reports whether the login password and the PIN are stored.
func (u *unlocker) stored() (password, pin bool) {
	has := func(key string) bool {
		v, err := u.secrets.Get(key)
		return err == nil && len(v) > 0
	}
	return has(secretLoginPassword), has(secretUnlockPIN)
}

// ready reports whether what unlocking needs is stored: the login
// password, and the PIN unless it unlocks without.
func (u *unlocker) ready(withoutPIN bool) bool {
	password, pin := u.stored()
	return password && (pin || withoutPIN)
}

// Unlock unlocks the screen when code is the PIN, or whatever it is when
// it unlocks without.
func (u *unlocker) Unlock(ctx context.Context, code string, withoutPIN bool) error {
	if !withoutPIN {
		if err := u.checkPIN(code); err != nil {
			return err
		}
	}
	password, err := u.secrets.Get(secretLoginPassword)
	if err != nil || len(password) == 0 {
		return errNoUnlock
	}
	return u.unlock(ctx, string(password))
}

// checkPIN compares code with the PIN in constant time, counting the
// wrong ones.
func (u *unlocker) checkPIN(code string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.now()
	if now.Before(u.until) {
		return errPINLockedOut
	}
	pin, err := u.secrets.Get(secretUnlockPIN)
	if err != nil || len(pin) == 0 {
		return errNoUnlock
	}
	if subtle.ConstantTimeCompare(pin, []byte(code)) == 1 {
		u.failures = 0
		return nil
	}
	u.failures++
	if u.failures >= maxPINFailures {
		u.failures, u.until = 0, now.Add(pinLockout)
		return errPINLockedOut
	}
	return errWrongPIN
}

// save stores what the user typed: the login password and the PIN, each
// only when given, so either can change alone.
func (u *unlocker) save(password, pin string) error {
	if pin != "" && !validPIN.MatchString(pin) {
		return errInvalidPIN
	}
	if password != "" {
		if err := u.secrets.Set(secretLoginPassword, []byte(password)); err != nil {
			return err
		}
	}
	if pin != "" {
		return u.secrets.Set(secretUnlockPIN, []byte(pin))
	}
	return nil
}

// forget removes them from the Keychain.
func (u *unlocker) forget() error {
	return errors.Join(u.secrets.Delete(secretLoginPassword), u.secrets.Delete(secretUnlockPIN))
}

// loadUnlock reads whether remote unlocking is set up, off the main
// thread: the Keychain may ask the user first.
func (a *app) loadUnlock() {
	go func() {
		password, pin := a.unlocker.stored()
		a.ui(func() {
			a.unlockHasPassword.Set(password)
			a.unlockHasPIN.Set(pin)
		})
	}()
}

// unlockReady reports whether the Keychain has what unlocking needs, as
// Settings has it. Read in a binding, it follows them.
func (a *app) unlockReady() bool {
	return a.unlockHasPassword.Get() && (a.unlockHasPIN.Get() || !a.draft.requirePIN.Get())
}

// setUnlockNote says how saving what unlocking needs went.
func (a *app) setUnlockNote(note string, failed bool) {
	a.unlockNote.Set(note)
	a.unlockFailed.Set(failed)
}

// saveUnlock stores the login password and the PIN as typed, and
// publishes the lock when they make unlocking ready.
func (a *app) saveUnlock() {
	password, pin := a.unlockPassword.Peek(), a.unlockPIN.Peek()
	if !a.draft.requirePIN.Peek() {
		// Hidden with the switch off: what it held stays unsaved.
		pin = ""
	}
	if pin != "" && !validPIN.MatchString(pin) {
		a.setUnlockNote(locales.UnlockInvalidPIN(), true)
		return
	}
	a.unlockSaving.Set(true)
	go func() {
		err := a.unlocker.save(password, pin)
		hasPassword, hasPIN := a.unlocker.stored()
		a.ui(func() {
			a.unlockSaving.Set(false)
			if err != nil {
				a.setUnlockNote(locales.UnlockSaveFailed(err.Error()), true)
				return
			}
			a.unlockPassword.Set("")
			a.unlockPIN.Set("")
			a.setUnlockNote(locales.UnlockSaved(), false)
			wasReady := a.unlockReady()
			a.unlockHasPassword.Set(hasPassword)
			a.unlockHasPIN.Set(hasPIN)
			if a.unlockReady() != wasReady {
				a.restartService()
			}
		})
	}()
}

// forgetUnlock removes them from the Keychain, and the lock from Home
// Assistant.
func (a *app) forgetUnlock() {
	go func() {
		err := a.unlocker.forget()
		a.ui(func() {
			a.unlockPassword.Set("")
			a.unlockPIN.Set("")
			a.setUnlockNote("", false)
			if err != nil {
				a.setUnlockNote(locales.UnlockSaveFailed(err.Error()), true)
			}
			wasReady := a.unlockReady()
			a.unlockHasPassword.Set(false)
			a.unlockHasPIN.Set(false)
			if wasReady {
				a.restartService()
			}
		})
	}()
}

// requestKeyAccess asks macOS to let the app type, and shows where the
// user allows it.
func requestKeyAccess() {
	if !system.RequestKeyAccess() {
		mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility")
	}
}

// unlockAttempted tells how an unlock Home Assistant asked for went: in
// Settings, and in a notification when it failed, which the user sees
// once at the Mac, as a wrong PIN should be seen.
func (a *app) unlockAttempted(err error) {
	result := unlockResultText(err)
	if err != nil {
		log.Printf("Mac2MQTT: unlock: %v", err)
		_ = mygo.NewNotification(mygo.NotificationOptions{
			Title: locales.UnlockFailedTitle(),
			Body:  result,
		}).Show()
	}
	a.ui(func() {
		a.unlockLast.Set(unlockAttempt{at: time.Now(), result: result, failed: err != nil})
	})
}

// unlockResultText says how an unlock went, in the app's language.
func unlockResultText(err error) string {
	switch {
	case err == nil:
		return locales.UnlockResultUnlocked()
	case errors.Is(err, errWrongPIN):
		return locales.UnlockResultWrongPIN()
	case errors.Is(err, errPINLockedOut):
		return locales.UnlockResultPaused()
	case errors.Is(err, errNoUnlock):
		return locales.UnlockNotReady()
	case errors.Is(err, system.ErrNoKeyAccess):
		return locales.UnlockResultNoAccess()
	case errors.Is(err, system.ErrNotOnConsole):
		return locales.UnlockResultNotOnConsole()
	case errors.Is(err, system.ErrStillLocked):
		return locales.UnlockResultStillLocked()
	case errors.Is(err, system.ErrPasswordInput):
		return locales.UnlockResultPasswordInput()
	case errors.Is(err, system.ErrNoPasswordField):
		return locales.UnlockResultNoPasswordField()
	case errors.Is(err, system.ErrUnlockInProgress):
		return locales.UnlockResultInProgress()
	case errors.Is(err, system.ErrUnlockedMeanwhile):
		return locales.UnlockResultMeanwhile()
	}
	return err.Error()
}
