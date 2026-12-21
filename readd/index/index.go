// Package index turns the store writes of committed blocks into the entries of readd's secondary indexes.
package index

import (
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"

	"github.com/productscience/inference/stream/streamv1"
)

// Addresses is the bech32 codec of the chain's account addresses.
var Addresses = addresscodec.NewBech32Codec("gonka")

// Op sets or deletes one key of an index.
type Op struct {
	Key    []byte
	Value  []byte
	Delete bool
}

// Definition is one index: the key prefixes it owns and how a store write changes it.
type Definition struct {
	Name     string
	Prefixes [][]byte
	// Ops returns no operations for a write the index does not cover.
	Ops func(write *streamv1.StoreWrite) ([]Op, error)
}

// Apply returns the operations of every write of commit in write order, or an error and no operations.
func (definition Definition) Apply(commit *streamv1.CommitFrame) ([]Op, error) {
	var ops []Op
	for _, write := range commit.Writes {
		next, err := definition.Ops(write)
		if err != nil {
			return nil, err
		}
		ops = append(ops, next...)
	}
	return ops, nil
}
