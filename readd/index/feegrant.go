package index

import (
	"bytes"
	"fmt"
	"slices"

	"cosmossdk.io/collections"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/address"
	"github.com/cosmos/cosmos-sdk/x/feegrant"

	"github.com/productscience/inference/stream/streamv1"
)

var (
	// FeegrantPrimaryPrefix holds every grant under the node's own key order, length-prefixed grantee then granter, with no value.
	FeegrantPrimaryPrefix = []byte("ix/feegrant/primary/")
	// FeegrantGranterPrefix holds the stored grant under length-prefixed granter then grantee.
	FeegrantGranterPrefix = []byte("ix/feegrant/granter/")
)

// feegrantKey is the key codec of the SDK feegrant keeper's FeeAllowance map.
var feegrantKey = collections.PairKeyCodec(
	sdk.LengthPrefixedAddressKey(sdk.AccAddressKey), //nolint:staticcheck // the feegrant store uses this layout
	sdk.LengthPrefixedAddressKey(sdk.AccAddressKey), //nolint:staticcheck // the feegrant store uses this layout
)

// Feegrant indexes the fee allowances by granter.
var Feegrant = Definition{Name: "feegrant", Prefixes: [][]byte{FeegrantPrimaryPrefix, FeegrantGranterPrefix}, Ops: feegrantWrite}

func feegrantWrite(write *streamv1.StoreWrite) ([]Op, error) {
	prefix := feegrant.FeeAllowanceKeyPrefix.Bytes()
	if write.Store != feegrant.StoreKey || !bytes.HasPrefix(write.Key, prefix) {
		return nil, nil
	}
	raw := write.Key[len(prefix):]
	read, pair, err := feegrantKey.Decode(raw)
	if err != nil || read != len(raw) {
		return nil, fmt.Errorf("decode feegrant key %x: read %d of %d bytes: %w", write.Key, read, len(raw), err)
	}
	return FeegrantEntries(pair.K1(), pair.K2(), write.Value, write.Delete)
}

// FeegrantEntries sets, or with remove deletes, the entries of the grant from granter to grantee whose stored bytes are value.
func FeegrantEntries(grantee, granter sdk.AccAddress, value []byte, remove bool) ([]Op, error) {
	if len(grantee) == 0 || len(granter) == 0 || len(grantee) > address.MaxAddrLen || len(granter) > address.MaxAddrLen {
		return nil, fmt.Errorf("feegrant addresses have %d and %d bytes", len(grantee), len(granter))
	}
	primary := slices.Concat(FeegrantPrimaryPrefix, address.MustLengthPrefix(grantee), address.MustLengthPrefix(granter))
	swapped := append(FeegrantByGranter(granter), address.MustLengthPrefix(grantee)...)
	return []Op{{Key: primary, Delete: remove}, {Key: swapped, Value: value, Delete: remove}}, nil
}

// FeegrantByGranter returns the prefix of the entries of one granter; what follows it is the length-prefixed grantee.
func FeegrantByGranter(granter sdk.AccAddress) []byte {
	return slices.Concat(FeegrantGranterPrefix, address.MustLengthPrefix(granter))
}
