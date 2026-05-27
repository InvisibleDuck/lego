package poweradmin

import (
	"net/url"
	"testing"

	"github.com/go-acme/lego/v5/internal/tester"
	"github.com/stretchr/testify/require"
)

const envDomain = envNamespace + "DOMAIN"

var envTest = tester.NewEnvTest(
	EnvAPIURL,
	EnvAPIKey,
	EnvUsername,
	EnvPassword).
	WithDomain(envDomain)

func TestNewDNSProvider(t *testing.T) {
	testCases := []struct {
		desc     string
		envVars  map[string]string
		expected string
	}{
		{
			desc: "success with API key",
			envVars: map[string]string{
				EnvAPIURL: "http://example.com",
				EnvAPIKey: "secret",
			},
		},
		{
			desc: "success with basic auth",
			envVars: map[string]string{
				EnvAPIURL:   "http://example.com",
				EnvUsername: "admin",
				EnvPassword: "password",
			},
		},
		{
			desc: "missing API URL",
			envVars: map[string]string{
				EnvAPIURL: "",
				EnvAPIKey: "secret",
			},
			expected: "poweradmin: some credentials information are missing: POWERADMIN_API_URL",
		},
		{
			desc: "missing credentials",
			envVars: map[string]string{
				EnvAPIURL: "http://example.com",
			},
			expected: "poweradmin: credentials missing: set POWERADMIN_API_KEY or both POWERADMIN_USERNAME and POWERADMIN_PASSWORD",
		},
		{
			desc: "incomplete basic auth (no password)",
			envVars: map[string]string{
				EnvAPIURL:   "http://example.com",
				EnvUsername: "admin",
			},
			expected: "poweradmin: credentials missing: set POWERADMIN_API_KEY or both POWERADMIN_USERNAME and POWERADMIN_PASSWORD",
		},
	}

	for _, test := range testCases {
		t.Run(test.desc, func(t *testing.T) {
			defer envTest.RestoreEnv()
			envTest.ClearEnv()

			envTest.Apply(test.envVars)

			p, err := NewDNSProvider()

			if test.expected == "" {
				require.NoError(t, err)
				require.NotNil(t, p)
				require.NotNil(t, p.config)
			} else {
				require.EqualError(t, err, test.expected)
			}
		})
	}
}

func TestNewDNSProviderConfig(t *testing.T) {
	testCases := []struct {
		desc     string
		apiKey   string
		username string
		password string
		host     *url.URL
		expected string
	}{
		{
			desc:   "success api key",
			apiKey: "secret",
			host:   mustParse("http://example.com"),
		},
		{
			desc:     "success basic auth",
			username: "admin",
			password: "pw",
			host:     mustParse("http://example.com"),
		},
		{
			desc:     "missing host",
			apiKey:   "secret",
			expected: "poweradmin: API URL missing",
		},
		{
			desc:     "missing credentials",
			host:     mustParse("http://example.com"),
			expected: "poweradmin: credentials missing: set POWERADMIN_API_KEY or both POWERADMIN_USERNAME and POWERADMIN_PASSWORD",
		},
	}

	for _, test := range testCases {
		t.Run(test.desc, func(t *testing.T) {
			config := NewDefaultConfig()
			config.APIKey = test.apiKey
			config.Username = test.username
			config.Password = test.password
			config.Host = test.host

			p, err := NewDNSProviderConfig(config)

			if test.expected == "" {
				require.NoError(t, err)
				require.NotNil(t, p)
				require.NotNil(t, p.config)
			} else {
				require.EqualError(t, err, test.expected)
			}
		})
	}
}

func TestLivePresentAndCleanup(t *testing.T) {
	if !envTest.IsLiveTest() {
		t.Skip("skipping live test")
	}

	envTest.RestoreEnv()

	provider, err := NewDNSProvider()
	require.NoError(t, err)

	err = provider.Present(t.Context(), envTest.GetDomain(), "tokenA", "123d==")
	require.NoError(t, err)

	err = provider.CleanUp(t.Context(), envTest.GetDomain(), "tokenA", "123d==")
	require.NoError(t, err)
}

func mustParse(rawURL string) *url.URL {
	u, err := url.Parse(rawURL)
	if err != nil {
		panic(err)
	}
	return u
}
