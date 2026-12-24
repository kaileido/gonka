package types

import (
	"fmt"
	"math"

	"github.com/productscience/inference/devshardfees"
)

var (
	KeySlashFractionInvalid              = []byte("SlashFractionInvalid")
	KeySlashFractionDowntime             = []byte("SlashFractionDowntime")
	KeyDowntimeMissedPercentageThreshold = []byte("DowntimeMissedPercentageThreshold")
	KeyGracePeriodEndEpoch               = []byte("GracePeriodEndEpoch")
	KeyBaseWeightRatio                   = []byte("BaseWeightRatio")
	KeyCollateralPerWeightUnit           = []byte("CollateralPerWeightUnit")
	// Vesting parameter keys for TokenomicsParams
	KeyWorkVestingPeriod   = []byte("WorkVestingPeriod")
	KeyRewardVestingPeriod = []byte("RewardVestingPeriod")
	// Bitcoin reward parameter keys
	KeyUseBitcoinRewards          = []byte("UseBitcoinRewards")
	KeyInitialEpochReward         = []byte("InitialEpochReward")
	KeyDecayRate                  = []byte("DecayRate")
	KeyGenesisEpoch               = []byte("GenesisEpoch")
	KeyUtilizationBonusFactor     = []byte("UtilizationBonusFactor")
	KeyFullCoverageBonusFactor    = []byte("FullCoverageBonusFactor")
	KeyPartialCoverageBonusFactor = []byte("PartialCoverageBonusFactor")
	// Dynamic pricing parameter keys
	KeyStabilityZoneLowerBound   = []byte("StabilityZoneLowerBound")
	KeyStabilityZoneUpperBound   = []byte("StabilityZoneUpperBound")
	KeyPriceElasticity           = []byte("PriceElasticity")
	KeyUtilizationWindowDuration = []byte("UtilizationWindowDuration")
	KeyMinPerTokenPrice          = []byte("MinPerTokenPrice")
	KeyBasePerTokenPrice         = []byte("BasePerTokenPrice")
	KeyGracePeriodEndEpochDP     = []byte("GracePeriodEndEpochDP")
	KeyGracePeriodPerTokenPrice  = []byte("GracePeriodPerTokenPrice")
)

// NewParams creates a new Params instance
func NewParams() Params {
	return Params{}
}

const (
	million = 1_000_000
	billion = 1_000_000_000
	year    = 365 * 24 * 60 * 60

	DynamicPricingEstimatedBlockSeconds = uint64(5)
	MaxRollingWindowBlocks              = uint64(500)
)

func UtilizationWindowToBlocks(utilizationWindowSeconds uint64) uint64 {
	return SecondsToBlocks(utilizationWindowSeconds)
}

func InvalidationsSamplePeriodToBlocks(invalidationsSamplePeriodSeconds uint64) uint64 {
	return SecondsToBlocks(invalidationsSamplePeriodSeconds)
}

func SecondsToBlocks(windowSeconds uint64) uint64 {
	windowBlocks := windowSeconds / DynamicPricingEstimatedBlockSeconds
	if windowBlocks == 0 {
		return 1
	}
	return windowBlocks
}

func WindowBlocksToSize(windowBlocks uint64) int64 {
	if windowBlocks == 0 {
		return 1
	}
	if windowBlocks > uint64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(windowBlocks)
}

const (
	LogprobsModeProcessed = "processed_logprobs"
	LogprobsModeRaw       = "raw_logprobs"
	DefaultLogprobsMode   = LogprobsModeProcessed

	DefaultPocValidationVoteThresholdBps uint32 = 5000
)

const (
	DefaultDevshardEscrowMinAmount     uint64 = 5_000_000_000
	DefaultDevshardEscrowMaxAmount     uint64 = 10_000_000_000
	DefaultDevshardMaxEscrowsPerEpoch  uint32 = 100
	DefaultDevshardGroupSize           uint32 = 16
	DefaultDevshardTokenPrice          uint64 = 1
	DefaultDevshardMaxNonce            uint32 = 1_000_000
	DefaultDevshardRequestsEnabled     bool   = true
	DefaultDevshardCreateDevshardFee   uint64 = devshardfees.DefaultCreateFee
	DefaultDevshardFeePerNonce         uint64 = devshardfees.DefaultFeePerNonce
	DefaultDevshardRefusalTimeout      int64  = 60
	DefaultDevshardExecutionTimeout    int64  = 32 * 60
	DefaultDevshardValidationRate      uint32 = 1000
	DefaultDevshardVoteThresholdFactor uint32 = 50
	// Must match devshard/types.DefaultChatFrameJoin / SignEvery.
	// SignEvery is content tokens between signatures. 61 is the old
	// "every 13 chunks at Join 5" cadence (1 + 12×5), stored as tokens.
	DefaultDevshardChatFrameJoin      uint32 = 5
	DefaultDevshardChatFrameSignEvery uint32 = 61
	// Caps must match devshard/transport MaxChatFrameJoin / SignEvery.
	MaxDevshardChatFrameJoin      uint32 = 64
	MaxDevshardChatFrameSignEvery uint32 = 4096

	DefaultMaintenanceEnabled                         = false
	DefaultMaintenanceMinScheduleLeadBlocks    uint64 = 100
	DefaultMaintenanceMaxWindowBlocks          uint64 = 200
	DefaultMaintenanceMaxConcurrentValidators  uint32 = 3
	DefaultMaintenanceMaxConcurrentPowerBps    uint32 = 1000 // 10% in basis points
	DefaultMaintenanceCreditCapBlocks          uint64 = 400
	DefaultMaintenanceCreditEarnPerEpochBlocks uint64 = 20

	DefaultPoCChallengeMaxActiveChallenges uint32 = 4
)

// Epoch-validation admission defaults. Each number is a per-participant cap,
// not a chain total. Live values are EpochValidationParams, set by genesis
// and by the v0.2.17 upgrade, then changed with MsgUpdateParams.
const (
	// DefaultMaxPositiveDistributionRows caps positive weight rows stored
	// for one participant and one model. Epoch 427's largest stored
	// distribution had 39 such rows.
	DefaultMaxPositiveDistributionRows = 256
	// MaxValidationsPerMessage rejects one fee-exempt validation batch.
	// One observed signer stored at most 40 votes in an epoch.
	MaxValidationsPerMessage = 128
	// DefaultMinEpochAcceptanceWeight is the historical raw-weight gate:
	// a participant and model entered the next epoch when claimed weight
	// was at least 1. Claimed weight is the store-commit count times the
	// time-normalization factor, before dynamic model coefficients.
	DefaultMinEpochAcceptanceWeight int64 = 1
)

// DefaultEpochValidationParams is the governance value written at genesis
// and by the v0.2.17 upgrade.
func DefaultEpochValidationParams() *EpochValidationParams {
	return &EpochValidationParams{
		MaxPositiveDistributionRows: DefaultMaxPositiveDistributionRows,
		MaxValidationsPerMessage:    MaxValidationsPerMessage,
		MinEpochAcceptanceWeight:    DefaultMinEpochAcceptanceWeight,
	}
}

// PositiveDistributionRowLimit is the governed cap on stored positive
// distribution rows for one participant and one model. A missing or zero
// value uses the default so stored params from before the field existed
// keep the same cap.
func (p *EpochValidationParams) PositiveDistributionRowLimit() int {
	if p == nil || p.MaxPositiveDistributionRows == 0 {
		return DefaultMaxPositiveDistributionRows
	}
	return int(p.MaxPositiveDistributionRows)
}

// ValidationsPerMessageLimit is the governed cap on one validation batch.
func (p *EpochValidationParams) ValidationsPerMessageLimit() int {
	if p == nil || p.MaxValidationsPerMessage == 0 {
		return MaxValidationsPerMessage
	}
	return int(p.MaxValidationsPerMessage)
}

// EpochAcceptanceWeightFloor is the governed minimum raw claimed weight for
// one participant and one model to enter the next epoch. A field that is
// still absent on stored params is read as the historical floor of 1.
func (p *EpochValidationParams) EpochAcceptanceWeightFloor() int64 {
	if p == nil || p.MinEpochAcceptanceWeight < 1 {
		return DefaultMinEpochAcceptanceWeight
	}
	return p.MinEpochAcceptanceWeight
}

func (p *EpochValidationParams) Validate() error {
	if p == nil {
		return nil
	}
	if p.MaxPositiveDistributionRows == 0 {
		return fmt.Errorf("epoch_validation_params.max_positive_distribution_rows must be greater than 0")
	}
	if p.MaxValidationsPerMessage == 0 {
		return fmt.Errorf("epoch_validation_params.max_validations_per_message must be greater than 0")
	}
	if p.MinEpochAcceptanceWeight < 1 {
		return fmt.Errorf("epoch_validation_params.min_epoch_acceptance_weight must be at least 1")
	}
	return nil
}

// Transaction admission defaults. Live values are TxAdmissionParams, set by
// genesis and by the v0.2.17 upgrade, then changed with MsgUpdateParams.
const (
	// DefaultMaxSignerAccountBytes is the largest stored size of an account
	// that a transaction may name as signer, fee payer or fee granter.
	//
	// It has to stay above the largest account the vesting fee group lets a
	// message create, plus what an account gains later: mainly its public
	// key, about 530 bytes for a 7-key multisig. No code ties the two. If
	// governance raises the vesting group's max_gas or lowers its msg_bytes
	// rate, larger accounts can be created, and this limit must rise with
	// them or such an account can never sign.
	DefaultMaxSignerAccountBytes uint64 = 8192
	// MinSignerAccountBytes is the lowest value governance may set. An
	// ordinary account is stored in about 160 bytes and one with a 7-key
	// multisig public key in about 700. A limit below those would reject
	// every transaction, including the vote that raises it again.
	MinSignerAccountBytes uint64 = 1024
	// MaxContractBlockedMsgPrefixes and MaxContractBlockedMsgPrefixLen bound
	// the list a contract message is matched against.
	MaxContractBlockedMsgPrefixes   = 64
	MaxContractBlockedMsgPrefixLen  = 256
	defaultContractBlockedMsgPrefix = "/cosmos.vesting."
)

// DefaultTxAdmissionParams is the governance value written at genesis and by
// the v0.2.17 upgrade. Contracts may not send vesting messages: the vesting
// fee group's rules run in ante and do not see a message a contract sends.
func DefaultTxAdmissionParams() *TxAdmissionParams {
	return &TxAdmissionParams{
		MaxSignerAccountBytes:      DefaultMaxSignerAccountBytes,
		ContractBlockedMsgPrefixes: []string{defaultContractBlockedMsgPrefix},
	}
}

// SignerAccountBytesLimit is the governed limit on the stored size of a
// signer, fee payer or fee granter account. A missing or zero value uses the
// default, so stored params from before the field existed have a limit.
func (p *TxAdmissionParams) SignerAccountBytesLimit() uint64 {
	if p == nil || p.MaxSignerAccountBytes == 0 {
		return DefaultMaxSignerAccountBytes
	}
	return p.MaxSignerAccountBytes
}

// BlockedContractMsgPrefixes is the governed list of message type URL
// prefixes a contract may not send. Missing params use the default list. An
// empty list on stored params blocks nothing: that is a governance choice.
func (p *TxAdmissionParams) BlockedContractMsgPrefixes() []string {
	if p == nil {
		return []string{defaultContractBlockedMsgPrefix}
	}
	return p.ContractBlockedMsgPrefixes
}

func (p *TxAdmissionParams) Validate() error {
	if p == nil {
		return nil
	}
	if p.MaxSignerAccountBytes < MinSignerAccountBytes {
		return fmt.Errorf("tx_admission_params.max_signer_account_bytes %d must be at least %d",
			p.MaxSignerAccountBytes, MinSignerAccountBytes)
	}
	if len(p.ContractBlockedMsgPrefixes) > MaxContractBlockedMsgPrefixes {
		return fmt.Errorf("tx_admission_params.contract_blocked_msg_prefixes has %d entries, more than %d",
			len(p.ContractBlockedMsgPrefixes), MaxContractBlockedMsgPrefixes)
	}
	seen := make(map[string]struct{}, len(p.ContractBlockedMsgPrefixes))
	for i, prefix := range p.ContractBlockedMsgPrefixes {
		if len(prefix) < 2 || prefix[0] != '/' {
			return fmt.Errorf("tx_admission_params.contract_blocked_msg_prefixes[%d] %q must start with / and name a type", i, prefix)
		}
		if len(prefix) > MaxContractBlockedMsgPrefixLen {
			return fmt.Errorf("tx_admission_params.contract_blocked_msg_prefixes[%d] is longer than %d bytes", i, MaxContractBlockedMsgPrefixLen)
		}
		if _, dup := seen[prefix]; dup {
			return fmt.Errorf("tx_admission_params.contract_blocked_msg_prefixes has duplicate %q", prefix)
		}
		seen[prefix] = struct{}{}
	}
	return nil
}
