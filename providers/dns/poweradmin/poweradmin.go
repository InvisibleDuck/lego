// Package poweradmin implements a DNS provider for solving the DNS-01 challenge using Poweradmin.
package poweradmin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/go-acme/lego/v5/challenge"
	"github.com/go-acme/lego/v5/challenge/dns01"
	"github.com/go-acme/lego/v5/platform/env"
	"github.com/go-acme/lego/v5/providers/dns/internal/clientdebug"
	"github.com/go-acme/lego/v5/providers/dns/poweradmin/internal"
)

// Environment variables names.
const (
	envNamespace = "POWERADMIN_"

	EnvAPIURL   = envNamespace + "API_URL"
	EnvAPIKey   = envNamespace + "API_KEY"
	EnvUsername = envNamespace + "USERNAME"
	EnvPassword = envNamespace + "PASSWORD"

	EnvTTL                = envNamespace + "TTL"
	EnvPropagationTimeout = envNamespace + "PROPAGATION_TIMEOUT"
	EnvPollingInterval    = envNamespace + "POLLING_INTERVAL"
	EnvHTTPTimeout        = envNamespace + "HTTP_TIMEOUT"
)

var _ challenge.ProviderTimeout = (*DNSProvider)(nil)

// Config is used to configure the creation of the DNSProvider.
type Config struct {
	APIKey   string
	Username string
	Password string
	Host     *url.URL

	PropagationTimeout time.Duration
	PollingInterval    time.Duration
	TTL                int
	HTTPClient         *http.Client
}

// NewDefaultConfig returns a default configuration for the DNSProvider.
func NewDefaultConfig() *Config {
	return &Config{
		TTL:                env.GetOrDefaultInt(EnvTTL, dns01.DefaultTTL),
		PropagationTimeout: env.GetOrDefaultSecond(EnvPropagationTimeout, 120*time.Second),
		PollingInterval:    env.GetOrDefaultSecond(EnvPollingInterval, 2*time.Second),
		HTTPClient: &http.Client{
			Timeout: env.GetOrDefaultSecond(EnvHTTPTimeout, 30*time.Second),
		},
	}
}

// DNSProvider implements the challenge.Provider interface.
type DNSProvider struct {
	config *Config
	client *internal.Client

	// recordIDs maps the ACME challenge token to the Poweradmin record ID
	// so CleanUp can delete the exact record created during Present.
	recordIDs   map[string]int
	recordIDsMu sync.Mutex
}

// NewDNSProvider returns a DNSProvider instance configured for Poweradmin.
// Credentials must be passed in the environment variables:
// POWERADMIN_API_URL and either POWERADMIN_API_KEY or POWERADMIN_USERNAME + POWERADMIN_PASSWORD.
func NewDNSProvider() (*DNSProvider, error) {
	values, err := env.Get(EnvAPIURL)
	if err != nil {
		return nil, fmt.Errorf("poweradmin: %w", err)
	}

	hostURL, err := url.Parse(values[EnvAPIURL])
	if err != nil {
		return nil, fmt.Errorf("poweradmin: %w", err)
	}

	config := NewDefaultConfig()
	config.Host = hostURL
	config.APIKey = env.GetOrFile(EnvAPIKey)
	config.Username = env.GetOrFile(EnvUsername)
	config.Password = env.GetOrFile(EnvPassword)

	return NewDNSProviderConfig(config)
}

// NewDNSProviderConfig return a DNSProvider instance configured for Poweradmin.
func NewDNSProviderConfig(config *Config) (*DNSProvider, error) {
	if config == nil {
		return nil, errors.New("poweradmin: the configuration of the DNS provider is nil")
	}

	if config.Host == nil || config.Host.Host == "" {
		return nil, errors.New("poweradmin: API URL missing")
	}

	if config.APIKey == "" && (config.Username == "" || config.Password == "") {
		return nil, errors.New("poweradmin: credentials missing: set POWERADMIN_API_KEY or both POWERADMIN_USERNAME and POWERADMIN_PASSWORD")
	}

	client := internal.NewClient(config.Host, config.APIKey, config.Username, config.Password)

	if config.HTTPClient != nil {
		client.HTTPClient = config.HTTPClient
	}

	client.HTTPClient = clientdebug.Wrap(client.HTTPClient)

	return &DNSProvider{
		config:    config,
		client:    client,
		recordIDs: make(map[string]int),
	}, nil
}

// Timeout returns the timeout and interval to use when checking for DNS propagation.
// Adjusting here to cope with spikes in propagation times.
func (d *DNSProvider) Timeout() (timeout, interval time.Duration) {
	return d.config.PropagationTimeout, d.config.PollingInterval
}

// Present creates a TXT record to fulfill the dns-01 challenge.
func (d *DNSProvider) Present(ctx context.Context, domain, token, keyAuth string) error {
	info := dns01.GetChallengeInfo(ctx, domain, keyAuth)

	authZone, err := dns01.DefaultClient().FindZoneByFqdn(ctx, info.EffectiveFQDN)
	if err != nil {
		return fmt.Errorf("poweradmin: could not find zone for domain %q: %w", domain, err)
	}

	zone, err := d.client.FindZoneByName(ctx, dns01.UnFqdn(authZone))
	if err != nil {
		return fmt.Errorf("poweradmin: find zone for %s: %w", authZone, err)
	}

	record := internal.Record{
		Name:    dns01.UnFqdn(info.EffectiveFQDN),
		Type:    "TXT",
		Content: info.Value,
		TTL:     d.config.TTL,
	}

	created, err := d.client.CreateRecord(ctx, zone.ID, record)
	if err != nil {
		return fmt.Errorf("poweradmin: create record: %w", err)
	}

	d.recordIDsMu.Lock()
	d.recordIDs[token] = created.ID
	d.recordIDsMu.Unlock()

	return nil
}

// CleanUp removes the TXT record matching the specified parameters.
func (d *DNSProvider) CleanUp(ctx context.Context, domain, token, keyAuth string) error {
	info := dns01.GetChallengeInfo(ctx, domain, keyAuth)

	authZone, err := dns01.DefaultClient().FindZoneByFqdn(ctx, info.EffectiveFQDN)
	if err != nil {
		return fmt.Errorf("poweradmin: could not find zone for domain %q: %w", domain, err)
	}

	zone, err := d.client.FindZoneByName(ctx, dns01.UnFqdn(authZone))
	if err != nil {
		return fmt.Errorf("poweradmin: find zone for %s: %w", authZone, err)
	}

	d.recordIDsMu.Lock()
	recordID, ok := d.recordIDs[token]
	d.recordIDsMu.Unlock()

	// Fallback: if we don't have a cached record ID, look it up by name/type/content.
	if !ok {
		records, err := d.client.ListRecords(ctx, zone.ID)
		if err != nil {
			return fmt.Errorf("poweradmin: list records: %w", err)
		}

		name := dns01.UnFqdn(info.EffectiveFQDN)
		for _, r := range records {
			if r.Type == "TXT" && r.Name == name && r.Content == info.Value {
				recordID = r.ID
				ok = true
				break
			}
		}

		if !ok {
			return fmt.Errorf("poweradmin: no existing record found for %s", info.EffectiveFQDN)
		}
	}

	if err := d.client.DeleteRecord(ctx, zone.ID, recordID); err != nil {
		return fmt.Errorf("poweradmin: delete record: %w", err)
	}

	d.recordIDsMu.Lock()
	delete(d.recordIDs, token)
	d.recordIDsMu.Unlock()

	return nil
}
