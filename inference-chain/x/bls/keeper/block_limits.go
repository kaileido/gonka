package keeper

// BlockLimits caps the threshold-signing work one EndBlock does; a zero field means the default for that limit.
type BlockLimits struct {
	MaxExpiredRequests             uint32
	MaxCompletedPostProcessRetries uint32
}

// DefaultBlockLimits returns the limits the chain runs with.
func DefaultBlockLimits() BlockLimits {
	return BlockLimits{
		MaxExpiredRequests:             defaultMaxExpiredRequestsPerBlock,
		MaxCompletedPostProcessRetries: defaultMaxCompletedPostProcessRetriesPerBlock,
	}
}

// Option customizes a Keeper at construction.
type Option func(*Keeper)

// WithBlockLimits replaces the per-block threshold-signing limits.
func WithBlockLimits(limits BlockLimits) Option {
	return func(k *Keeper) {
		k.limits = limits
	}
}
