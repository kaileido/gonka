package stream

import (
	"fmt"

	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	"github.com/spf13/cast"
)

// DefaultRingBlocks is how many committed blocks the ring holds for a reader that is behind or reconnecting.
const DefaultRingBlocks = 64

const (
	configSection       = "stream"
	configKeyEnabled    = configSection + ".enabled"
	configKeyRingBlocks = configSection + ".ring-blocks"
	minimumRingBlocks   = 1
)

// Config is the [stream] section of app.toml.
type Config struct {
	Enabled    bool `mapstructure:"enabled"`
	RingBlocks int  `mapstructure:"ring-blocks"`
}

// ConfigTemplate is appended to the SDK app.toml template; it renders a Config found under the field Stream.
const ConfigTemplate = `
###############################################################################
###                            Stream Publisher                             ###
###############################################################################

# See inference-chain/stream/README.md.
[stream]

# Publish every committed block to the unix socket <home>/data/stream.sock.
enabled = {{ .Stream.Enabled }}

# Number of committed blocks kept in memory for a reader that is behind.
ring-blocks = {{ .Stream.RingBlocks }}
`

// DefaultConfig is the publisher switched off with the default ring size.
func DefaultConfig() Config {
	return Config{Enabled: false, RingBlocks: DefaultRingBlocks}
}

// ConfigFromOptions reads the [stream] section; a key that is absent keeps its default.
func ConfigFromOptions(options servertypes.AppOptions) (Config, error) {
	config := DefaultConfig()
	if value := options.Get(configKeyEnabled); value != nil {
		enabled, err := cast.ToBoolE(value)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", configKeyEnabled, err)
		}
		config.Enabled = enabled
	}
	if value := options.Get(configKeyRingBlocks); value != nil {
		blocks, err := cast.ToIntE(value)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", configKeyRingBlocks, err)
		}
		config.RingBlocks = blocks
	}
	if config.RingBlocks < minimumRingBlocks {
		return Config{}, fmt.Errorf("%s is %d, it must be at least %d", configKeyRingBlocks, config.RingBlocks, minimumRingBlocks)
	}
	return config, nil
}
