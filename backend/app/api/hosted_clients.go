package main

import (
	"strings"
	"time"

	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
)

// wireHostedClients configures the optional read-only SaaS clients from the
// deployment configuration. App-key access fails closed when the account
// status source is not configured; a partial subscription pair leaves the
// subscription read unavailable.
func (a *app) wireHostedClients() {
	if !a.conf.Cloud.Enabled || a.services == nil {
		return
	}
	statusURL := strings.TrimSpace(a.conf.Cloud.HostedAccountStatusURL)
	statusToken := strings.TrimSpace(a.conf.Cloud.HostedAccountStatusToken)
	if a.services.AppKeys != nil && a.services.AppKeys.AccountStatus == nil && statusURL != "" && statusToken != "" {
		a.services.AppKeys.AccountStatus = services.NewHostedAccountStatusService(services.HostedAccountStatusSettings{
			StatusURL: statusURL,
			Token:     statusToken,
			Lease:     time.Duration(a.conf.Cloud.HostedAccountStatusLeaseSeconds) * time.Second,
		})
	}
	subscriptionURL := strings.TrimSpace(a.conf.Cloud.SubscriptionURL)
	subscriptionToken := strings.TrimSpace(a.conf.Cloud.SubscriptionToken)
	if a.services.Subscription == nil && subscriptionURL != "" && subscriptionToken != "" {
		a.services.Subscription = services.NewSubscriptionService(services.SubscriptionSettings{
			URL:        subscriptionURL,
			Token:      subscriptionToken,
			InstanceID: a.conf.Cloud.InstanceID,
		})
	}
}
