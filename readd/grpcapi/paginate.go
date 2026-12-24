package grpcapi

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/cockroachdb/pebble"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/address"
	sdkquery "github.com/cosmos/cosmos-sdk/types/query"
	"github.com/cosmos/cosmos-sdk/x/feegrant"

	"readd/index"
	"readd/store"
)

// Primary keys below are what the node calls a key of the feegrant map: length-prefixed grantee then granter, without the store prefix.

// grantScan walks the grants of one granter whose primary key is in [from, to), in the node's primary key order.
type grantScan struct {
	iterator *pebble.Iterator
	reverse  bool
	started  bool
	prefix   []byte
	suffix   []byte
	from, to []byte
}

// granteeBound returns the part of a primary key bound that the granter index is ordered by.
func granteeBound(primary []byte) []byte {
	return primary[:min(len(primary), 1+int(primary[0]))]
}

func newGrantScan(view *store.View, granter sdk.AccAddress, from, to []byte, reverse bool) (*grantScan, error) {
	prefix := index.FeegrantByGranter(granter)
	lower, upper := prefix, storetypes.PrefixEndBytes(prefix)
	if len(from) > 0 {
		lower = slices.Concat(prefix, granteeBound(from))
	}
	if len(to) > 0 {
		upper = storetypes.PrefixEndBytes(slices.Concat(prefix, granteeBound(to)))
	}
	if bytes.Compare(lower, upper) > 0 {
		upper = lower
	}
	iterator, err := view.Iterator(lower, upper)
	if err != nil {
		return nil, err
	}
	return &grantScan{iterator: iterator, reverse: reverse, prefix: prefix, suffix: address.MustLengthPrefix(granter), from: from, to: to}, nil
}

// next returns the primary key and stored bytes of the next grant, and false after the last.
func (scan *grantScan) next() (primary, value []byte, ok bool) {
	for {
		var valid bool
		switch {
		case !scan.started && scan.reverse:
			valid = scan.iterator.Last()
		case !scan.started:
			valid = scan.iterator.First()
		case scan.reverse:
			valid = scan.iterator.Prev()
		default:
			valid = scan.iterator.Next()
		}
		scan.started = true
		if !valid {
			return nil, nil, false
		}
		primary = slices.Concat(scan.iterator.Key()[len(scan.prefix):], scan.suffix)
		if (scan.from != nil && bytes.Compare(primary, scan.from) < 0) || (scan.to != nil && bytes.Compare(primary, scan.to) >= 0) {
			continue
		}
		return primary, scan.iterator.Value(), true
	}
}

// primaryKeys reads the primary keys of every granter, which the node's next_key can name.
type primaryKeys struct{ iterator *pebble.Iterator }

func newPrimaryKeys(view *store.View) (primaryKeys, error) {
	iterator, err := view.Iterator(index.FeegrantPrimaryPrefix, storetypes.PrefixEndBytes(index.FeegrantPrimaryPrefix))
	return primaryKeys{iterator}, err
}

func (keys primaryKeys) current(valid bool) []byte {
	if !valid {
		return nil
	}
	return bytes.Clone(keys.iterator.Key()[len(index.FeegrantPrimaryPrefix):])
}

func (keys primaryKeys) seek(primary []byte) []byte {
	return slices.Concat(index.FeegrantPrimaryPrefix, primary)
}

// after returns the key that follows primary in the iteration direction, or nil.
func (keys primaryKeys) after(primary []byte, reverse bool) []byte {
	if reverse {
		return keys.current(keys.iterator.SeekLT(keys.seek(primary)))
	}
	return keys.current(keys.iterator.SeekGE(append(keys.seek(primary), 0)))
}

// last returns the final key of the iteration if it lies beyond primary, or nil.
func (keys primaryKeys) last(primary []byte, reverse bool) []byte {
	if reverse {
		if first := keys.current(keys.iterator.First()); bytes.Compare(first, primary) < 0 {
			return first
		}
		return nil
	}
	if last := keys.current(keys.iterator.Last()); bytes.Compare(last, primary) > 0 {
		return last
	}
	return nil
}

// filteredReverseEnd is the exclusive end of a reverse page of the filtered dialect: the node starts at the first key at or above the requested one.
func (keys primaryKeys) filteredReverseEnd(key []byte) ([]byte, error) {
	ceiling := keys.current(keys.iterator.SeekGE(keys.seek(key)))
	if ceiling == nil {
		return nil, nil
	}
	if keys.after(ceiling, false) == nil {
		return nil, errors.New("invalid request, the reverse key is the last key of the store")
	}
	return append(ceiling, 0), nil
}

// paginateGrants reproduces the node's pagination of AllowancesByGranter in the dialect the index was bootstrapped with.
func paginateGrants(view *store.View, granter sdk.AccAddress, requested *sdkquery.PageRequest) (grants []*feegrant.Grant, page *sdkquery.PageResponse, err error) {
	request := sdkquery.PageRequest{}
	if requested != nil {
		request = *requested
	}
	if request.Limit == 0 {
		request.Limit, request.CountTotal = sdkquery.DefaultLimit, true
	}
	if len(request.Key) == 0 {
		request.Key = nil
	}
	if request.Offset > 0 && request.Key != nil {
		return nil, nil, fmt.Errorf("invalid request, either offset or key is expected, got both")
	}
	keys, err := newPrimaryKeys(view)
	if err != nil {
		return nil, nil, err
	}
	defer func() { err = errors.Join(err, keys.iterator.Close()) }()

	var from, to []byte
	switch {
	case request.Key == nil:
	case !request.Reverse:
		from = request.Key
	case view.Dialect == store.DialectFiltered:
		if to, err = keys.filteredReverseEnd(request.Key); err != nil {
			return nil, nil, err
		}
	default:
		to = storetypes.PrefixEndBytes(request.Key)
	}
	scan, err := newGrantScan(view, granter, from, to, request.Reverse)
	if err != nil {
		return nil, nil, err
	}
	defer func() { err = errors.Join(err, scan.iterator.Close()) }()

	collect := func(value []byte) error {
		grant := &feegrant.Grant{}
		if err := grant.Unmarshal(value); err != nil {
			return fmt.Errorf("unmarshal an indexed grant: %w", err)
		}
		grants = append(grants, grant)
		return nil
	}
	page = &sdkquery.PageResponse{}
	switch {
	case request.Key != nil:
		err = pageByKey(view.Dialect, request, scan, keys, collect, page)
	case view.Dialect == store.DialectFiltered:
		err = pageFiltered(request, scan, collect, page)
	default:
		err = pageCollection(request, scan, keys, collect, page)
	}
	if err != nil {
		return nil, nil, err
	}
	return grants, page, nil
}

// pageByKey names as next_key the grant after the last one returned: of any granter in the filtered dialect, of this granter in the collection one.
func pageByKey(dialect store.Dialect, request sdkquery.PageRequest, scan *grantScan, keys primaryKeys, collect func([]byte) error, page *sdkquery.PageResponse) error {
	var last []byte
	count := uint64(0)
	for primary, value, ok := scan.next(); ok; primary, value, ok = scan.next() {
		if count == request.Limit {
			if dialect == store.DialectCollections {
				page.NextKey = primary
			}
			break
		}
		if err := collect(value); err != nil {
			return err
		}
		last = primary
		count++
	}
	if dialect == store.DialectFiltered && count == request.Limit {
		page.NextKey = keys.after(last, request.Reverse)
	}
	return nil
}

// pageFiltered follows query.GenericFilteredPaginate: next_key is the first grant past the page and total counts every grant of the granter.
func pageFiltered(request sdkquery.PageRequest, scan *grantScan, collect func([]byte) error, page *sdkquery.PageResponse) error {
	end := request.Offset + request.Limit
	hits := uint64(0)
	for primary, value, ok := scan.next(); ok; primary, value, ok = scan.next() {
		if hits >= request.Offset && hits < end {
			if err := collect(value); err != nil {
				return err
			}
		}
		hits++
		if hits == end+1 {
			if page.NextKey == nil {
				page.NextKey = primary
			}
			if !request.CountTotal {
				break
			}
		}
	}
	if request.CountTotal {
		page.Total = hits
	}
	return nil
}

// pageCollection follows query.CollectionFilteredPaginate, whose next_key can name a grant of another granter.
func pageCollection(request sdkquery.PageRequest, scan *grantScan, keys primaryKeys, collect func([]byte) error, page *sdkquery.PageResponse) error {
	var last []byte
	count, skipped := uint64(0), uint64(0)
	for primary, value, ok := scan.next(); ok; primary, value, ok = scan.next() {
		if count < request.Limit {
			if skipped < request.Offset {
				skipped++
				continue
			}
			if err := collect(value); err != nil {
				return err
			}
			last = primary
			count++
			continue
		}
		if !request.CountTotal {
			break
		}
		if page.NextKey == nil {
			page.NextKey = primary
		}
		count++
	}
	switch {
	case !request.CountTotal:
		if count == request.Limit {
			page.NextKey = keys.after(last, request.Reverse)
		}
	case count == request.Limit:
		page.NextKey = keys.last(last, request.Reverse)
	}
	if request.CountTotal {
		page.Total = count + request.Offset
	}
	return nil
}
