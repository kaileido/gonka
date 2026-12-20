package queryapitest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	"cosmossdk.io/math"
	"github.com/cometbft/cometbft/crypto/ed25519"
	cometproto "github.com/cometbft/cometbft/proto/tendermint/types"
	comettypes "github.com/cometbft/cometbft/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cosmosed25519 "github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/store/v2/rootmulti"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdktypes "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/cosmos/gogoproto/proto"
	blstypes "github.com/productscience/inference/x/bls/types"
	inferencetypes "github.com/productscience/inference/x/inference/types"
	restrictionstypes "github.com/productscience/inference/x/restrictions/types"
	"github.com/stretchr/testify/require"
	blst "github.com/supranational/blst/bindings/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"common/queryapi"
)

const (
	goldenChainID          = "gonka-golden"
	goldenCurrentEpoch     = uint64(7)
	goldenValidatorCount   = 150
	goldenSecondPageKey    = "participants-page-two"
	goldenUnavailableError = "chain node is unavailable"
)

// goldenBackends are the chain services one case serves; a nil service is not registered.
type goldenBackends struct {
	inference    inferencetypes.QueryServer
	comet        cmtservice.ServiceServer
	bls          blstypes.QueryServer
	restrictions restrictionstypes.QueryServer
}

// goldenHandlers wires fresh Handlers to the given services over one in-process connection.
func goldenHandlers(t *testing.T, backends goldenBackends) *queryapi.Handlers {
	t.Helper()
	return queryapi.NewHandlers(goldenChain(goldenConnection(t, backends)))
}

// goldenChain is the chain client over one in-process connection.
func goldenChain(connection grpc.ClientConnInterface) *fakeChain {
	return &fakeChain{
		inferenceQC: inferencetypes.NewQueryClient(connection),
		blsQC:       blstypes.NewQueryClient(connection),
		restrictQC:  restrictionstypes.NewQueryClient(connection),
		cometSC:     cmtservice.NewServiceClient(connection),
	}
}

// goldenConnection serves the given services on an in-process listener and dials it; the server and the connection close with the test.
func goldenConnection(t *testing.T, backends goldenBackends) *grpc.ClientConn {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	if backends.inference != nil {
		inferencetypes.RegisterQueryServer(server, backends.inference)
	}
	if backends.comet != nil {
		cmtservice.RegisterServiceServer(server, backends.comet)
	}
	if backends.bls != nil {
		blstypes.RegisterQueryServer(server, backends.bls)
	}
	if backends.restrictions != nil {
		restrictionstypes.RegisterQueryServer(server, backends.restrictions)
	}
	go func() { _ = server.Serve(listener) }()
	connection, err := grpc.NewClient("passthrough://bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { server.Stop(); _ = listener.Close(); _ = connection.Close() })
	return connection
}

// goldenInference serves fixed inference-module data; failure, when set, answers every query.
type goldenInference struct {
	inferencetypes.UnimplementedQueryServer
	failure          error
	parentGroup      *inferencetypes.EpochGroupData
	modelGroups      map[string]*inferencetypes.EpochGroupData
	models           []inferencetypes.Model
	participantPages map[string]*inferencetypes.QueryParticipantsWithBalancesResponse
	accounts         map[string]*inferencetypes.QueryAccountByAddressResponse
	epochInfo        *inferencetypes.QueryEpochInfoResponse
	pocBatches       map[int64]*inferencetypes.QueryPocBatchesForStageResponse
	excluded         []*inferencetypes.ExcludedParticipant
	bridgeAddresses  []inferencetypes.BridgeContractAddress
}

func (s *goldenInference) CurrentEpochGroupData(_ context.Context, _ *inferencetypes.QueryCurrentEpochGroupDataRequest) (*inferencetypes.QueryCurrentEpochGroupDataResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	return &inferencetypes.QueryCurrentEpochGroupDataResponse{EpochGroupData: *s.parentGroup}, nil
}

func (s *goldenInference) EpochGroupData(_ context.Context, req *inferencetypes.QueryGetEpochGroupDataRequest) (*inferencetypes.QueryGetEpochGroupDataResponse, error) {
	group, found := s.modelGroups[req.ModelId]
	if !found {
		return nil, status.Error(codes.NotFound, "model group not found")
	}
	return &inferencetypes.QueryGetEpochGroupDataResponse{EpochGroupData: *group}, nil
}

func (s *goldenInference) ModelsAll(_ context.Context, _ *inferencetypes.QueryModelsAllRequest) (*inferencetypes.QueryModelsAllResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	return &inferencetypes.QueryModelsAllResponse{Model: s.models}, nil
}

func (s *goldenInference) ParticipantsWithBalances(_ context.Context, req *inferencetypes.QueryParticipantsWithBalancesRequest) (*inferencetypes.QueryParticipantsWithBalancesResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	var pageKey string
	if req.Pagination != nil {
		pageKey = string(req.Pagination.Key)
	}
	return s.participantPages[pageKey], nil
}

func (s *goldenInference) AccountByAddress(_ context.Context, req *inferencetypes.QueryAccountByAddressRequest) (*inferencetypes.QueryAccountByAddressResponse, error) {
	account, found := s.accounts[req.Address]
	if !found {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return account, nil
}

func (s *goldenInference) EpochInfo(_ context.Context, _ *inferencetypes.QueryEpochInfoRequest) (*inferencetypes.QueryEpochInfoResponse, error) {
	return s.epochInfo, nil
}

func (s *goldenInference) PocBatchesForStage(_ context.Context, req *inferencetypes.QueryPocBatchesForStageRequest) (*inferencetypes.QueryPocBatchesForStageResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	if batches, found := s.pocBatches[req.BlockHeight]; found {
		return batches, nil
	}
	return &inferencetypes.QueryPocBatchesForStageResponse{}, nil
}

func (s *goldenInference) ExcludedParticipants(_ context.Context, _ *inferencetypes.QueryExcludedParticipantsRequest) (*inferencetypes.QueryExcludedParticipantsResponse, error) {
	return &inferencetypes.QueryExcludedParticipantsResponse{Items: s.excluded}, nil
}

func (s *goldenInference) GetCurrentEpoch(_ context.Context, _ *inferencetypes.QueryGetCurrentEpochRequest) (*inferencetypes.QueryGetCurrentEpochResponse, error) {
	return &inferencetypes.QueryGetCurrentEpochResponse{Epoch: goldenCurrentEpoch}, nil
}

func (s *goldenInference) BridgeAddressesByChain(_ context.Context, req *inferencetypes.QueryBridgeAddressesByChainRequest) (*inferencetypes.QueryBridgeAddressesByChainResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	return &inferencetypes.QueryBridgeAddressesByChainResponse{Addresses: s.bridgeAddresses}, nil
}

// goldenModelsInference serves a parent epoch group whose sub-groups give three models: one with a repository, one without, and one whose group is missing.
func goldenModelsInference() *goldenInference {
	return &goldenInference{
		parentGroup: &inferencetypes.EpochGroupData{
			EpochIndex:         goldenCurrentEpoch,
			UnitOfComputePrice: 1000,
			SubGroupModels:     []string{"model-with-repository", "model-without-repository", "model-without-group"},
		},
		modelGroups: map[string]*inferencetypes.EpochGroupData{
			"model-with-repository": {ModelSnapshot: &inferencetypes.Model{
				Id: "model-with-repository", ContextWindow: 32768, UnitsOfComputePerToken: 3, HfRepo: "example-org/model-with-repository",
			}},
			"model-without-repository": {ModelSnapshot: &inferencetypes.Model{
				Id: "model-without-repository", ContextWindow: 8192, UnitsOfComputePerToken: 5,
			}},
		},
		models: []inferencetypes.Model{
			{ProposedBy: "gonka1proposer", Id: "model-with-repository", UnitsOfComputePerToken: 3, ContextWindow: 32768, Quantization: "fp8", HfRepo: "example-org/model-with-repository", HfCommit: "0123abcd", ModelArgs: []string{"--tensor-parallel-size", "2"}, VRam: 80, ThroughputPerNonce: 1000, ValidationThreshold: &inferencetypes.Decimal{Value: 85, Exponent: -2}},
			{ProposedBy: "gonka1proposer", Id: "model-without-repository", UnitsOfComputePerToken: 5, ContextWindow: 8192},
		},
	}
}

// goldenParticipantsInference serves two pages of participants, the second reached through the first page's next key.
func goldenParticipantsInference() *goldenInference {
	participant := func(address string, weight int32, coinBalance int64) inferencetypes.Participant {
		return inferencetypes.Participant{Address: address, Weight: weight, InferenceUrl: "https://" + address + ".example.test", CoinBalance: coinBalance}
	}
	return &goldenInference{participantPages: map[string]*inferencetypes.QueryParticipantsWithBalancesResponse{
		"": {
			BlockHeight: 4200,
			Pagination:  &query.PageResponse{NextKey: []byte(goldenSecondPageKey)},
			Participants: []inferencetypes.ParticipantWithBalance{
				{Participant: participant("gonka1participantone", 100, 7), Balances: sdktypes.NewCoins(sdktypes.NewCoin("ngonka", math.NewInt(5000)))},
				{Participant: participant("gonka1participanttwo", 250, 0), Balances: sdktypes.NewCoins(sdktypes.NewCoin("uother", math.NewInt(9)))},
			},
		},
		goldenSecondPageKey: {
			BlockHeight: 4201,
			Participants: []inferencetypes.ParticipantWithBalance{
				{Participant: participant("gonka1participantthree", 50, 12), Balances: sdktypes.NewCoins(sdktypes.NewCoin("ngonka", math.NewInt(123456789)))},
			},
		},
	}}
}

// goldenEpochInference serves the epoch parameters and an excluded list for the epoch routes.
func goldenEpochInference() *goldenInference {
	return &goldenInference{
		epochInfo: &inferencetypes.QueryEpochInfoResponse{
			BlockHeight: 1150,
			LatestEpoch: inferencetypes.Epoch{Index: goldenCurrentEpoch, PocStartBlockHeight: 1000},
			Params: inferencetypes.Params{EpochParams: &inferencetypes.EpochParams{
				EpochLength: 100, EpochMultiplier: 1, EpochShift: 3, DefaultUnitOfComputePrice: 100,
				PocStageDuration: 10, PocExchangeDuration: 2, PocValidationDelay: 2, PocValidationDuration: 10,
				SetNewValidatorsDelay: 1, InferenceValidationCutoff: 5, InferencePruningEpochThreshold: 2,
				InferencePruningMax: 100, PocPruningMax: 100, PocSlotAllocation: &inferencetypes.Decimal{Value: 5, Exponent: -1},
				ConfirmationPocSafetyWindow: 50,
			}},
		},
		excluded: []*inferencetypes.ExcludedParticipant{
			{Address: "gonka1excludedone", EpochIndex: goldenCurrentEpoch, Reason: "low weight", ExclusionBlockHeight: 1090},
			{Address: "gonka1excludedtwo", EpochIndex: goldenCurrentEpoch, Reason: "missed validation", ExclusionBlockHeight: 1120},
		},
	}
}

// goldenEpochComet serves 150 validators over two pages and a block with a proof. missing answers the active-participants query as not found.
type goldenEpochComet struct {
	*pagedValidatorsComet
	missing bool
}

func newGoldenEpochComet(t *testing.T, missing bool) *goldenEpochComet {
	t.Helper()
	comet := newPagedValidatorsComet(goldenValidatorCount)
	activeParticipants := inferencetypes.ActiveParticipants{
		CreatedAtBlockHeight: 100,
		EpochGroupId:         goldenCurrentEpoch,
		EpochId:              goldenCurrentEpoch,
		PocStartBlockHeight:  90,
		EffectiveBlockHeight: 105,
		CapWeightApplied:     true,
		Participants: []*inferencetypes.ActiveParticipant{
			{Index: "gonka1participantone", ValidatorKey: "MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=", Weight: 100, CapWeight: 90, InferenceUrl: "https://one.example.test", Models: []string{"model-with-repository"}},
			{Index: "gonka1participanttwo", ValidatorKey: "not base64 !", Weight: 250, CapWeight: 250, InferenceUrl: "https://two.example.test"},
		},
	}
	value, err := proto.Marshal(&activeParticipants)
	require.NoError(t, err)
	comet.value = value
	return &goldenEpochComet{pagedValidatorsComet: comet, missing: missing}
}

func (c *goldenEpochComet) ABCIQuery(ctx context.Context, req *cmtservice.ABCIQueryRequest) (*cmtservice.ABCIQueryResponse, error) {
	if c.missing {
		return &cmtservice.ABCIQueryResponse{Code: 1, Log: "key not found"}, nil
	}
	return c.stubEpochParticipantsComet.ABCIQuery(ctx, req)
}

func (c *goldenEpochComet) GetBlockByHeight(ctx context.Context, req *cmtservice.GetBlockByHeightRequest) (*cmtservice.GetBlockByHeightResponse, error) {
	return c.stubEpochParticipantsComet.GetBlockByHeight(ctx, req)
}

// goldenNodeComet answers the node-info query behind /v1/versions.
type goldenNodeComet struct {
	cmtservice.UnimplementedServiceServer
	failure error
}

func (c *goldenNodeComet) GetNodeInfo(_ context.Context, _ *cmtservice.GetNodeInfoRequest) (*cmtservice.GetNodeInfoResponse, error) {
	if c.failure != nil {
		return nil, c.failure
	}
	return &cmtservice.GetNodeInfoResponse{ApplicationVersion: &cmtservice.VersionInfo{Name: "golden-node", AppName: "goldend", Version: "1.2.3", GitCommit: "abcdef0"}}, nil
}

// goldenSigner is a deterministic validator that signs the commit for the block after the one it commits.
type goldenSigner struct {
	privateKey ed25519.PrivKey
}

func newGoldenSigner(seed string) goldenSigner {
	return goldenSigner{privateKey: ed25519.GenPrivKeyFromSecret([]byte(seed))}
}

func (s goldenSigner) publicKey() []byte { return s.privateKey.PubKey().Bytes() }

// commitFor signs the precommit that the block at blockHeight carries as its last commit.
func (s goldenSigner) commitFor(t *testing.T, blockHeight int64) *comettypes.Commit {
	t.Helper()
	blockID := comettypes.BlockID{
		Hash:          bytes.Repeat([]byte{0x11}, 32),
		PartSetHeader: comettypes.PartSetHeader{Total: 1, Hash: bytes.Repeat([]byte{0x22}, 32)},
	}
	signedAt := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	vote := &comettypes.Vote{
		Type:             cometproto.PrecommitType,
		Height:           blockHeight - 1,
		BlockID:          blockID,
		Timestamp:        signedAt,
		ValidatorAddress: s.privateKey.PubKey().Address(),
	}
	signature, err := s.privateKey.Sign(comettypes.VoteSignBytes(goldenChainID, vote.ToProto()))
	require.NoError(t, err)
	return &comettypes.Commit{
		Height:  blockHeight - 1,
		BlockID: blockID,
		Signatures: []comettypes.CommitSig{{
			BlockIDFlag:      comettypes.BlockIDFlagCommit,
			ValidatorAddress: vote.ValidatorAddress,
			Timestamp:        signedAt,
			Signature:        signature,
		}},
	}
}

// goldenCommitComet serves a block carrying a commit signed by signer and a one-validator set holding validator.
type goldenCommitComet struct {
	cmtservice.UnimplementedServiceServer
	signer      goldenSigner
	validator   goldenSigner
	blockHeight int64
	blockFailed error
	commit      *comettypes.Commit
}

func newGoldenCommitComet(t *testing.T, signer, validator goldenSigner, blockHeight int64) *goldenCommitComet {
	t.Helper()
	return &goldenCommitComet{signer: signer, validator: validator, blockHeight: blockHeight, commit: signer.commitFor(t, blockHeight)}
}

func (c *goldenCommitComet) GetBlockByHeight(_ context.Context, req *cmtservice.GetBlockByHeightRequest) (*cmtservice.GetBlockByHeightResponse, error) {
	if c.blockFailed != nil {
		return nil, c.blockFailed
	}
	return &cmtservice.GetBlockByHeightResponse{SdkBlock: &cmtservice.Block{
		Header:     cmtservice.Header{ChainID: goldenChainID, Height: req.Height},
		LastCommit: c.commit.ToProto(),
	}}, nil
}

func (c *goldenCommitComet) GetValidatorSetByHeight(_ context.Context, _ *cmtservice.GetValidatorSetByHeightRequest) (*cmtservice.GetValidatorSetByHeightResponse, error) {
	anyKey, err := codectypes.NewAnyWithValue(&cosmosed25519.PubKey{Key: c.validator.publicKey()})
	if err != nil {
		return nil, err
	}
	return &cmtservice.GetValidatorSetByHeightResponse{
		Validators: []*cmtservice.Validator{{PubKey: anyKey, VotingPower: 10}},
		Pagination: &query.PageResponse{Total: 1},
	}, nil
}

// goldenBLS serves a completed epoch with real group key and signature points, and signing requests by hex id.
type goldenBLS struct {
	blstypes.UnimplementedQueryServer
	failure         error
	groupPublicKey  []byte
	finalSignature  []byte
	signingRequests map[string]*blstypes.ThresholdSigningRequest
}

// newGoldenBLS derives the group key (G2) and signature (G1) from a fixed secret, so the uncompressed forms in the body do not change between runs.
func newGoldenBLS(failure error) *goldenBLS {
	secretKey := blst.KeyGen(bytes.Repeat([]byte{0x42}, 32))
	groupPublicKey := new(blst.P2Affine).From(secretKey).Compress()
	finalSignature := new(blst.P1Affine).Sign(secretKey, []byte("golden message"), []byte("GOLDEN_DST")).Compress()
	return &goldenBLS{failure: failure, groupPublicKey: groupPublicKey, finalSignature: finalSignature}
}

func (s *goldenBLS) EpochBLSData(_ context.Context, req *blstypes.QueryEpochBLSDataRequest) (*blstypes.QueryEpochBLSDataResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	return &blstypes.QueryEpochBLSDataResponse{EpochData: blstypes.EpochBLSData{
		EpochId:                     req.EpochId,
		ITotalSlots:                 100,
		TSlotsDegree:                50,
		DkgPhase:                    blstypes.DKGPhase_DKG_PHASE_COMPLETED,
		DealingPhaseDeadlineBlock:   2000,
		VerifyingPhaseDeadlineBlock: 2100,
		GroupPublicKey:              s.groupPublicKey,
		ValidationSignature:         s.finalSignature,
		ValidDealers:                []bool{true, false},
	}}, nil
}

func (s *goldenBLS) SigningStatus(_ context.Context, req *blstypes.QuerySigningStatusRequest) (*blstypes.QuerySigningStatusResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	signingRequest, found := s.signingRequests[string(req.RequestId)]
	if !found {
		return nil, status.Error(codes.NotFound, "signing request not found")
	}
	return &blstypes.QuerySigningStatusResponse{SigningRequest: *signingRequest}, nil
}

// goldenRestrictions serves one active restriction, one exemption and one usage entry; failure, when set, answers every query.
type goldenRestrictions struct {
	restrictionstypes.UnimplementedQueryServer
	failure error
}

func (s *goldenRestrictions) TransferRestrictionStatus(_ context.Context, _ *restrictionstypes.QueryTransferRestrictionStatusRequest) (*restrictionstypes.QueryTransferRestrictionStatusResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	return &restrictionstypes.QueryTransferRestrictionStatusResponse{IsActive: true, RestrictionEndBlock: 1000000, CurrentBlockHeight: 4200, RemainingBlocks: 995800}, nil
}

func (s *goldenRestrictions) TransferExemptions(_ context.Context, _ *restrictionstypes.QueryTransferExemptionsRequest) (*restrictionstypes.QueryTransferExemptionsResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	return &restrictionstypes.QueryTransferExemptionsResponse{Exemptions: []restrictionstypes.EmergencyTransferExemption{
		{ExemptionId: "exemption-one", FromAddress: "gonka1from", ToAddress: "gonka1to", MaxAmount: "1000", UsageLimit: 3, ExpiryBlock: 900000, Justification: "fixed test exemption"},
	}}, nil
}

func (s *goldenRestrictions) ExemptionUsage(_ context.Context, req *restrictionstypes.QueryExemptionUsageRequest) (*restrictionstypes.QueryExemptionUsageResponse, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	return &restrictionstypes.QueryExemptionUsageResponse{UsageEntries: []restrictionstypes.ExemptionUsage{
		{ExemptionId: req.ExemptionId, AccountAddress: req.AccountAddress, UsageCount: 2},
	}}, nil
}

// goldenProof is a value stored under the active-participants key of a real multistore, with the proof and app hash a node would return for it.
type goldenProof struct {
	value    []byte
	appHash  []byte
	proofOps []byte
}

// newGoldenProof commits the value in an in-memory store and asks it for a membership proof, which is what /v1/verify-proof checks.
func newGoldenProof(t *testing.T, epoch uint64, value []byte) goldenProof {
	t.Helper()
	store := rootmulti.NewStore(dbm.NewMemDB(), log.NewNopLogger())
	storeKey := storetypes.NewKVStoreKey("inference")
	store.MountStoreWithDB(storeKey, storetypes.StoreTypeIAVL, nil)
	require.NoError(t, store.LoadLatestVersion())
	dataKey := inferencetypes.ActiveParticipantsFullKey(epoch)
	store.GetKVStore(storeKey).Set(dataKey, value)
	commit := store.Commit()
	response, err := store.Query(&storetypes.RequestQuery{Path: "/inference/key", Data: dataKey, Height: commit.Version, Prove: true})
	require.NoError(t, err)
	require.NotNil(t, response.ProofOps)
	proofOps, err := json.Marshal(response.ProofOps)
	require.NoError(t, err)
	return goldenProof{value: value, appHash: commit.Hash, proofOps: proofOps}
}

// request is the body of POST /v1/verify-proof for the proof, claiming claimedValue is stored under the key.
func (p goldenProof) request(epoch uint64, claimedValue []byte) string {
	return fmt.Sprintf(`{"epoch":%d,"value":"%x","app_hash":"%x","proof_ops":%s}`, epoch, claimedValue, p.appHash, p.proofOps)
}
