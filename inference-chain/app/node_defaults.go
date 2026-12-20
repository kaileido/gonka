package app

// DefaultDBBackend is the database backend of the application store and of CometBFT in a new home; an existing data directory keeps the backend it was written with.
const DefaultDBBackend = "pebbledb"

// DefaultIAVLCacheSize is the per-store IAVL node cache of a new home, a starting value that the storage gate in replayd/README.md ("Storage settings") replaces with a measured one.
const DefaultIAVLCacheSize = 100_000

// DefaultQueryGasLimit bounds the gas of one gRPC or REST query so that a read cannot run unbounded.
const DefaultQueryGasLimit = 10_000_000
