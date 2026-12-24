package v1compat

import (
	"fmt"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	cosmosed25519 "github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	gogoproto "github.com/cosmos/gogoproto/proto"

	"common/queryapi/gen"
	"common/utils"
)

// validatorToDapiJSON encodes a Comet validator in the legacy dapi shape:
// hex-uppercase address, base64 pub_key string, and numeric int64 fields.
// Legacy dapi marshaled native comet types.Validator with encoding/json, so
// voting_power / proposer_priority were JSON numbers, not strings.
func validatorToDapiJSON(v *cmtservice.Validator) (gen.RawProtoJson, error) {
	if v == nil {
		return nil, fmt.Errorf("nil validator")
	}
	if v.PubKey == nil {
		return nil, fmt.Errorf("validator %q missing pub_key", v.Address)
	}

	var sdkPubKey cosmosed25519.PubKey
	if err := gogoproto.Unmarshal(v.PubKey.Value, &sdkPubKey); err != nil {
		return nil, err
	}

	pubKeyStr := utils.PubKeyToString(&sdkPubKey)
	address, err := utils.ValidatorKeyToHexAddress(pubKeyStr)
	if err != nil {
		return nil, err
	}

	return gen.RawProtoJson(map[string]any{
		"address":           address,
		"pub_key":           pubKeyStr,
		"voting_power":      v.VotingPower,
		"proposer_priority": v.ProposerPriority,
	}), nil
}

// Validators encodes a validator set in the legacy dapi shape.
func Validators(vals []*cmtservice.Validator) ([]gen.RawProtoJson, error) {
	if len(vals) == 0 {
		return []gen.RawProtoJson{}, nil
	}

	out := make([]gen.RawProtoJson, len(vals))
	for i, v := range vals {
		raw, err := validatorToDapiJSON(v)
		if err != nil {
			return nil, err
		}
		out[i] = raw
	}
	return out, nil
}
