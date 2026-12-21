package bootstrap

import (
	"context"
	"fmt"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdkquery "github.com/cosmos/cosmos-sdk/types/query"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/cosmos/cosmos-sdk/x/feegrant"
	icatypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/types"

	"readd/index"
)

const (
	accountsPath   = "/cosmos.auth.v1beta1.Query/Accounts"
	allowancesPath = "/cosmos.feegrant.v1beta1.Query/Allowances"
)

// Feegrant crawls every account and reads the grants it holds, because a grant creates its grantee's account.
var Feegrant = Source{Definition: index.Feegrant, crawl: crawlFeegrant}

func crawlFeegrant(ctx context.Context, query queryFunc, seed func([]index.Op) error) error {
	var next []byte
	for {
		accounts := &authtypes.QueryAccountsResponse{}
		if err := query(ctx, accountsPath, &authtypes.QueryAccountsRequest{Pagination: &sdkquery.PageRequest{Key: next, Limit: pageLimit}}, accounts); err != nil {
			return err
		}
		var ops []index.Op
		for _, account := range accounts.Accounts {
			grantee, err := accountAddress(account)
			if err != nil {
				return err
			}
			grants, err := granteeEntries(ctx, query, grantee)
			if err != nil {
				return err
			}
			ops = append(ops, grants...)
		}
		if err := seed(ops); err != nil {
			return err
		}
		if accounts.Pagination == nil || len(accounts.Pagination.NextKey) == 0 {
			return nil
		}
		next = accounts.Pagination.NextKey
	}
}

func granteeEntries(ctx context.Context, query queryFunc, grantee string) ([]index.Op, error) {
	var ops []index.Op
	var next []byte
	for {
		response := &feegrant.QueryAllowancesResponse{}
		if err := query(ctx, allowancesPath, &feegrant.QueryAllowancesRequest{Grantee: grantee, Pagination: &sdkquery.PageRequest{Key: next, Limit: pageLimit}}, response); err != nil {
			return nil, err
		}
		for _, grant := range response.Allowances {
			granterAddress, err := index.Addresses.StringToBytes(grant.Granter)
			if err != nil {
				return nil, fmt.Errorf("granter %q: %w", grant.Granter, err)
			}
			granteeAddress, err := index.Addresses.StringToBytes(grant.Grantee)
			if err != nil {
				return nil, fmt.Errorf("grantee %q: %w", grant.Grantee, err)
			}
			value, err := grant.Marshal()
			if err != nil {
				return nil, fmt.Errorf("marshal the grant of %s to %s: %w", grant.Granter, grant.Grantee, err)
			}
			entries, err := index.FeegrantEntries(granteeAddress, granterAddress, value, false)
			if err != nil {
				return nil, err
			}
			ops = append(ops, entries...)
		}
		if response.Pagination == nil || len(response.Pagination.NextKey) == 0 {
			return ops, nil
		}
		next = response.Pagination.NextKey
	}
}

// accountAddress reads the address of an account; a type it does not know is an error, because skipping one would lose its grants.
func accountAddress(account *codectypes.Any) (string, error) {
	var decoded interface{ Unmarshal([]byte) error }
	var address func() string
	switch account.TypeUrl {
	case "/cosmos.auth.v1beta1.BaseAccount":
		base := &authtypes.BaseAccount{}
		decoded, address = base, func() string { return base.Address }
	case "/cosmos.auth.v1beta1.ModuleAccount":
		module := &authtypes.ModuleAccount{}
		decoded, address = module, func() string { return module.Address }
	case "/cosmos.vesting.v1beta1.BaseVestingAccount":
		vesting := &vestingtypes.BaseVestingAccount{}
		decoded, address = vesting, func() string { return baseAddress(vesting) }
	case "/cosmos.vesting.v1beta1.ContinuousVestingAccount":
		vesting := &vestingtypes.ContinuousVestingAccount{}
		decoded, address = vesting, func() string { return baseAddress(vesting.BaseVestingAccount) }
	case "/cosmos.vesting.v1beta1.DelayedVestingAccount":
		vesting := &vestingtypes.DelayedVestingAccount{}
		decoded, address = vesting, func() string { return baseAddress(vesting.BaseVestingAccount) }
	case "/cosmos.vesting.v1beta1.PeriodicVestingAccount":
		vesting := &vestingtypes.PeriodicVestingAccount{}
		decoded, address = vesting, func() string { return baseAddress(vesting.BaseVestingAccount) }
	case "/cosmos.vesting.v1beta1.PermanentLockedAccount":
		vesting := &vestingtypes.PermanentLockedAccount{}
		decoded, address = vesting, func() string { return baseAddress(vesting.BaseVestingAccount) }
	case "/ibc.applications.interchain_accounts.v1.InterchainAccount":
		interchain := &icatypes.InterchainAccount{}
		decoded, address = interchain, func() string { return interchain.Address }
	default:
		return "", fmt.Errorf("unknown account type %s", account.TypeUrl)
	}
	if err := decoded.Unmarshal(account.Value); err != nil {
		return "", fmt.Errorf("unmarshal %s: %w", account.TypeUrl, err)
	}
	return address(), nil
}

func baseAddress(vesting *vestingtypes.BaseVestingAccount) string {
	return vesting.Address
}
