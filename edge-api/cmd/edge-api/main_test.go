package main

import (
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfig_DerivesRPCURLFromGRPCHost(t *testing.T) {
	// Adding the query fallback must not break a deployment that only sets the
	// gRPC endpoint, so the RPC endpoint is derived from the same host.
	t.Setenv(envChainGRPCURL, "node:9090")
	t.Setenv(envChainRPCURL, "")

	cfg, err := loadConfig()
	require.NoError(t, err)

	assert.Equal(t, "node:9090", cfg.ChainGRPCURL)
	assert.Equal(t, "http://node:26657", cfg.ChainRPCURL)
	assert.True(t, cfg.ChainRPCDerived)
	assert.Equal(t, defaultPort, cfg.Port)
}

func TestLoadConfig_ExplicitRPCURLWins(t *testing.T) {
	t.Setenv(envChainGRPCURL, "node:9090")
	t.Setenv(envChainRPCURL, "http://other:36657")

	cfg, err := loadConfig()
	require.NoError(t, err)

	assert.Equal(t, "http://other:36657", cfg.ChainRPCURL)
	assert.False(t, cfg.ChainRPCDerived)
}

func TestLoadConfig_RequiresGRPCURL(t *testing.T) {
	t.Setenv(envChainGRPCURL, "")
	t.Setenv(envChainRPCURL, "http://node:26657")

	_, err := loadConfig()
	require.ErrorContains(t, err, envChainGRPCURL)
}

func TestLoadConfig_RejectsUnparsablePort(t *testing.T) {
	t.Setenv(envChainGRPCURL, "node:9090")
	t.Setenv(envPort, "not-a-port")

	_, err := loadConfig()
	require.ErrorContains(t, err, envPort)
}

func TestLoadConfig_ReadsPort(t *testing.T) {
	t.Setenv(envChainGRPCURL, "node:9090")
	t.Setenv(envPort, "19090")

	cfg, err := loadConfig()
	require.NoError(t, err)
	assert.Equal(t, 19090, cfg.Port)
}

func TestLoadConfig_ShutdownDefaults(t *testing.T) {
	t.Setenv(envChainGRPCURL, "node:9090")

	cfg, err := loadConfig()
	require.NoError(t, err)

	assert.Equal(t, 5*time.Second, cfg.DrainAnnounce)
	assert.Equal(t, 2*time.Minute, cfg.ShutdownBudget)
}

func TestLoadConfig_ReadsShutdownDurations(t *testing.T) {
	t.Setenv(envChainGRPCURL, "node:9090")
	t.Setenv(envDrainAnnounce, "0s")
	t.Setenv(envShutdownBudget, "45s")

	cfg, err := loadConfig()
	require.NoError(t, err)

	// Zero is legitimate: it means nothing is health-checking this instance.
	assert.Equal(t, time.Duration(0), cfg.DrainAnnounce)
	assert.Equal(t, 45*time.Second, cfg.ShutdownBudget)
}

func TestLoadConfig_RejectsBadShutdownDurations(t *testing.T) {
	// A typo in a shutdown budget must fail at boot, not during an outage.
	for _, tc := range []struct{ name, key, value string }{
		{"unparsable announce", envDrainAnnounce, "5"},
		{"unparsable budget", envShutdownBudget, "forever"},
		{"negative announce", envDrainAnnounce, "-1s"},
		{"short announce", envDrainAnnounce, "4s"},
		{"zero budget", envShutdownBudget, "0s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envChainGRPCURL, "node:9090")
			t.Setenv(tc.key, tc.value)

			_, err := loadConfig()
			require.ErrorContains(t, err, tc.key)
		})
	}
}

func TestLoadConfig_AcceptsDrainAnnounceBoundary(t *testing.T) {
	t.Setenv(envChainGRPCURL, "node:9090")
	t.Setenv(envDrainAnnounce, minDrainAnnounce.String())

	cfg, err := loadConfig()
	require.NoError(t, err)
	assert.Equal(t, minDrainAnnounce, cfg.DrainAnnounce)
}

func TestAwaitDrainAnnouncement_WaitsOutTheWindow(t *testing.T) {
	start := time.Now()
	sig := awaitDrainAnnouncement(75*time.Millisecond, make(chan os.Signal))
	assert.Nil(t, sig)
	assert.GreaterOrEqual(t, time.Since(start), 75*time.Millisecond)
}

func TestAwaitDrainAnnouncement_ReturnsSecondSignal(t *testing.T) {
	force := make(chan os.Signal, 1)
	force <- syscall.SIGTERM

	start := time.Now()
	sig := awaitDrainAnnouncement(30*time.Second, force)
	assert.Equal(t, syscall.SIGTERM, sig)
	assert.Less(t, time.Since(start), 5*time.Second,
		"a second signal must not wait out the announce window")
}

func TestAwaitDrainAnnouncement_ZeroWindowReturnsImmediately(t *testing.T) {
	start := time.Now()
	sig := awaitDrainAnnouncement(0, make(chan os.Signal))
	assert.Nil(t, sig)
	assert.Less(t, time.Since(start), time.Second)
}

// Test flow:
//  1. Load the config with the commit source unset, then set to each supported value with padding, then to values that are not supported.
//  2. Expect comet-ws by default, the supported values kept, and an error that names the variable for any other value.
func TestLoadConfig_CommitSource(t *testing.T) {
	t.Setenv(envChainGRPCURL, "node:9090")

	cfg, err := loadConfig()
	require.NoError(t, err)
	assert.Equal(t, "comet-ws", cfg.CommitSource)

	t.Setenv(envReaddURL, "http://readd:26680")
	for _, supported := range []string{"comet-ws", "readd", "none"} {
		t.Setenv(envCommitSource, " "+supported+" ")
		cfg, err = loadConfig()
		require.NoError(t, err)
		assert.Equal(t, supported, cfg.CommitSource)
	}

	for _, unsupported := range []string{"comet", "NONE"} {
		t.Setenv(envCommitSource, unsupported)
		_, err = loadConfig()
		require.Error(t, err, unsupported)
		assert.Contains(t, err.Error(), envCommitSource)
	}
}

// Test flow:
//  1. Start the commit events with the source set to none.
//  2. Expect no channel and no error, so the server keeps reading the chain per request.
func TestStartCommitEvents_NoneStartsNothing(t *testing.T) {
	events, err := startCommitEvents(t.Context(), config{CommitSource: commitSourceNone})

	require.NoError(t, err)
	assert.Nil(t, events)
}

// Test flow:
//  1. Load the config with the readd source and no READD_URL, then with a padded URL.
//  2. Expect an error that names READD_URL for the first and the trimmed URL for the second.
func TestLoadConfig_ReaddNeedsItsURL(t *testing.T) {
	t.Setenv(envChainGRPCURL, "node:9090")
	t.Setenv(envCommitSource, "readd")

	_, err := loadConfig()
	require.Error(t, err)
	assert.Contains(t, err.Error(), envReaddURL)

	t.Setenv(envReaddURL, " http://readd:26680 ")
	cfg, err := loadConfig()
	require.NoError(t, err)
	assert.Equal(t, "http://readd:26680", cfg.ReaddURL)
}

// Test flow:
//  1. Load the config with the shadow rate unset, at both ends of its range, and with values outside it or not numbers.
//  2. Expect the default of one percent when unset, the two bounds accepted, and an error that names the variable for the others.
func TestLoadConfig_ShadowRate(t *testing.T) {
	t.Setenv(envChainGRPCURL, "node:9090")

	cfg, err := loadConfig()
	require.NoError(t, err)
	assert.Equal(t, defaultShadowRate, cfg.ShadowRate)

	for raw, want := range map[string]float64{"0": 0, "1": 1, " 0.25 ": 0.25} {
		t.Setenv(envShadowRate, raw)
		cfg, err = loadConfig()
		require.NoError(t, err, raw)
		assert.Equal(t, want, cfg.ShadowRate, raw)
	}
	for _, invalid := range []string{"-0.1", "1.01", "NaN", "often"} {
		t.Setenv(envShadowRate, invalid)
		_, err = loadConfig()
		require.Error(t, err, invalid)
		assert.Contains(t, err.Error(), envShadowRate)
	}
}
