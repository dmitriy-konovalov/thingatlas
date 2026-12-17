package main

import "github.com/sysadminsmedia/homebox/backend/internal/sys/analyticsconsent"

// hostedAnalyticsHandler builds the hosted core analytics consent resolver
// from the deployment configuration. Standalone mode and incomplete settings
// leave it fail closed.
func (a *app) hostedAnalyticsHandler() *analyticsconsent.Handler {
	return analyticsconsent.NewHandler(analyticsconsent.Options{
		CloudEnabled:  a.conf.Cloud.Enabled,
		CounterID:     a.conf.Cloud.YandexMetrikaCounterID,
		ConsentSecret: a.conf.Cloud.AnalyticsConsentSecret,
		CookieDomain:  a.conf.Cloud.AnalyticsConsentCookieDomain,
		LandingURL:    a.conf.Cloud.AnalyticsLandingURL,
		TrustProxy:    a.conf.Options.TrustProxy,
		Hostname:      a.conf.Options.Hostname,
	})
}
