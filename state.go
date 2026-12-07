package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/config"
)

// settingsDraft holds the settings as Settings edits them, a signal for
// each of its controls: they save once no field is being edited, as
// macOS's settings apply.
type settingsDraft struct {
	host, username, password, clientID *ui.Signal[string]
	discovery, baseTopic, deviceName   *ui.Signal[string]
	language                           *ui.Signal[string]
	// The numbers' fields edit float64 values while the user types.
	port, interval                     *ui.Signal[float64]
	reporting, tls, skipVerify, retain *ui.Signal[bool]
	remoteUnlock                       *ui.Signal[bool]
	// requirePIN is the Require PIN switch, the opposite of
	// UnlockWithoutPIN.
	requirePIN *ui.Signal[bool]
}

func newSettingsDraft() settingsDraft {
	str := func() *ui.Signal[string] { return ui.NewSignal("") }
	flag := func() *ui.Signal[bool] { return ui.NewSignal(false) }
	return settingsDraft{
		host: str(), username: str(), password: str(), clientID: str(),
		discovery: str(), baseTopic: str(), deviceName: str(), language: str(),
		port: ui.NewSignal(0.0), interval: ui.NewSignal(0.0),
		reporting: flag(), tls: flag(), skipVerify: flag(), retain: flag(),
		remoteUnlock: flag(), requirePIN: flag(),
	}
}

// load puts cfg into the controls.
func (d settingsDraft) load(cfg config.Config) {
	d.host.Set(cfg.Broker.Host)
	d.username.Set(cfg.Broker.Username)
	d.password.Set(cfg.Broker.Password)
	d.clientID.Set(cfg.Broker.ClientID)
	d.discovery.Set(cfg.HomeAssistant.DiscoveryPrefix)
	d.baseTopic.Set(cfg.HomeAssistant.BaseTopic)
	d.deviceName.Set(cfg.HomeAssistant.DeviceName)
	d.language.Set(cfg.UI.Language)
	d.port.Set(float64(cfg.Broker.Port))
	d.interval.Set(float64(cfg.Reporting.IntervalSeconds))
	d.reporting.Set(cfg.Reporting.Enabled)
	d.tls.Set(cfg.Broker.TLS)
	d.skipVerify.Set(cfg.Broker.InsecureSkipVerify)
	d.retain.Set(cfg.Reporting.Retain)
	d.remoteUnlock.Set(cfg.HomeAssistant.RemoteUnlock)
	d.requirePIN.Set(!cfg.HomeAssistant.UnlockWithoutPIN)
}

// over returns base with what the controls hold. Read in a binding, it
// follows every control but the language's, which changeLanguage applies
// at once, rather than autosaving with the others and reconnecting.
func (d settingsDraft) over(base config.Config) config.Config {
	base.Broker.Host = d.host.Get()
	base.Broker.Username = d.username.Get()
	base.Broker.Password = d.password.Get()
	base.Broker.ClientID = d.clientID.Get()
	base.HomeAssistant.DiscoveryPrefix = d.discovery.Get()
	base.HomeAssistant.BaseTopic = d.baseTopic.Get()
	base.HomeAssistant.DeviceName = d.deviceName.Get()
	base.Broker.Port = int(d.port.Get())
	base.Reporting.IntervalSeconds = int(d.interval.Get())
	base.Reporting.Enabled = d.reporting.Get()
	base.Broker.TLS = d.tls.Get()
	base.Broker.InsecureSkipVerify = d.skipVerify.Get()
	base.Reporting.Retain = d.retain.Get()
	base.HomeAssistant.RemoteUnlock = d.remoteUnlock.Get()
	base.HomeAssistant.UnlockWithoutPIN = !d.requirePIN.Get()
	return base
}

// unlockAttempt is the last time Home Assistant asked to unlock, and how
// it went.
type unlockAttempt struct {
	at     time.Time
	result string
	failed bool
}
