package main

import (
	"context"
	"time"

	"mac2mqtt/internal/discover"
	"mac2mqtt/internal/service"
	"mac2mqtt/locales"
)

// findBrokers looks for brokers on the network, for the welcome to offer,
// once at a time. It asks macOS for Local Network access the first time;
// refused, it finds none.
func (a *app) findBrokers() {
	if a.searching.Peek() {
		return
	}
	a.searching.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		found := discover.Find(ctx, 2*time.Second)
		a.ui(func() {
			a.found.Set(found)
			a.searching.Set(false)
		})
	}()
}

// useBroker puts a broker found into Settings, which save it, where its
// user name and password go.
func (a *app) useBroker(b discover.Broker) {
	a.draft.host.Set(b.Host)
	a.draft.tls.Set(b.TLS)
	a.draft.port.Set(float64(b.Port))
	a.tab.Set(tabSettings)
}

// testConnection connects with the settings as edited, and says how it
// went.
func (a *app) testConnection() {
	if a.testing.Peek() {
		return
	}
	cfg := a.pendingDraft()
	a.testing.Set(true)
	a.testResult.Set("")
	a.testFailed.Set(false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := service.TestConnection(ctx, cfg, nil)
		a.ui(func() {
			a.testing.Set(false)
			if err != nil {
				a.testResult.Set(locales.TestFailed(err.Error()))
				a.testFailed.Set(true)
				return
			}
			a.testResult.Set(locales.TestSucceeded(cfg.BrokerAddress()))
		})
	}()
}
