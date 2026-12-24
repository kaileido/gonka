// Package compare summarizes one height of one app and compares the reference with the candidate.
package compare

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"

	abci "github.com/cometbft/cometbft/abci/types"

	"replayd/changeset"
)

// Names of the fields that Compare reports as different.
const (
	MismatchAppHash               = "app_hash"
	MismatchEvents                = "events_sha256"
	MismatchChangeset             = "changeset_sha256"
	MismatchValidatorUpdates      = "validator_updates_sha256"
	MismatchConsensusParamUpdates = "consensus_param_updates_sha256"
	noConsensusParamUpdates       = "none"
)

// TxSummary is the part of a transaction result that the comparator checks; the log and the info are compared as hashes.
type TxSummary struct {
	Code       uint32 `json:"code"`
	Codespace  string `json:"codespace"`
	GasWanted  int64  `json:"gas_wanted"`
	GasUsed    int64  `json:"gas_used"`
	DataSHA256 string `json:"data_sha256"`
	LogSHA256  string `json:"log_sha256"`
	InfoSHA256 string `json:"info_sha256"`
}

// Summary is what one app produced at one height.
type Summary struct {
	AppHash                     string
	Txs                         []TxSummary
	EventsSHA256                string
	ChangesetSHA256             string
	ValidatorUpdatesSHA256      string
	ConsensusParamUpdatesSHA256 string
}

// Line is the JSON line written for each height; Txs and the hashes come from the reference.
type Line struct {
	Height                      int64       `json:"height"`
	AppHashReference            string      `json:"app_hash_reference"`
	AppHashCandidate            string      `json:"app_hash_candidate"`
	Txs                         []TxSummary `json:"txs"`
	EventsSHA256                string      `json:"events_sha256"`
	ChangesetSHA256             string      `json:"changeset_sha256"`
	ValidatorUpdatesSHA256      string      `json:"validator_updates_sha256"`
	ConsensusParamUpdatesSHA256 string      `json:"consensus_param_updates_sha256"`
}

// Summarize reduces a FinalizeBlock response and the committed changeset to a Summary.
func Summarize(response *abci.ResponseFinalizeBlock, changes []changeset.Change) (Summary, error) {
	summary := Summary{
		AppHash:         hex.EncodeToString(response.AppHash),
		Txs:             []TxSummary{},
		ChangesetSHA256: changeset.Hash(changes),
	}
	for _, result := range response.TxResults {
		summary.Txs = append(summary.Txs, TxSummary{
			Code:       result.Code,
			Codespace:  result.Codespace,
			GasWanted:  result.GasWanted,
			GasUsed:    result.GasUsed,
			DataSHA256: digest(result.Data),
			LogSHA256:  digest([]byte(result.Log)),
			InfoSHA256: digest([]byte(result.Info)),
		})
	}
	eventsHasher := sha256.New()
	writeCount(eventsHasher, len(response.Events))
	for index := range response.Events {
		if err := writeMarshaled(eventsHasher, &response.Events[index]); err != nil {
			return Summary{}, fmt.Errorf("block event %d: %w", index, err)
		}
	}
	for txIndex, result := range response.TxResults {
		writeCount(eventsHasher, len(result.Events))
		for index := range result.Events {
			if err := writeMarshaled(eventsHasher, &result.Events[index]); err != nil {
				return Summary{}, fmt.Errorf("event %d of tx %d: %w", index, txIndex, err)
			}
		}
	}
	summary.EventsSHA256 = hex.EncodeToString(eventsHasher.Sum(nil))
	updatesHasher := sha256.New()
	for index := range response.ValidatorUpdates {
		if err := writeMarshaled(updatesHasher, &response.ValidatorUpdates[index]); err != nil {
			return Summary{}, fmt.Errorf("validator update %d: %w", index, err)
		}
	}
	summary.ValidatorUpdatesSHA256 = hex.EncodeToString(updatesHasher.Sum(nil))
	summary.ConsensusParamUpdatesSHA256 = noConsensusParamUpdates
	if response.ConsensusParamUpdates != nil {
		encoded, err := response.ConsensusParamUpdates.Marshal()
		if err != nil {
			return Summary{}, fmt.Errorf("consensus param updates: %w", err)
		}
		summary.ConsensusParamUpdatesSHA256 = digest(encoded)
	}
	return summary, nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Compare returns the height's line and the names of the fields where candidate differs from reference; empty means equal.
func Compare(height int64, reference, candidate Summary) (Line, []string) {
	line := Line{
		Height:                      height,
		AppHashReference:            reference.AppHash,
		AppHashCandidate:            candidate.AppHash,
		Txs:                         reference.Txs,
		EventsSHA256:                reference.EventsSHA256,
		ChangesetSHA256:             reference.ChangesetSHA256,
		ValidatorUpdatesSHA256:      reference.ValidatorUpdatesSHA256,
		ConsensusParamUpdatesSHA256: reference.ConsensusParamUpdatesSHA256,
	}
	var mismatches []string
	if reference.AppHash != candidate.AppHash {
		mismatches = append(mismatches, MismatchAppHash)
	}
	if len(reference.Txs) != len(candidate.Txs) {
		mismatches = append(mismatches, fmt.Sprintf("txs: %d results in reference, %d in candidate", len(reference.Txs), len(candidate.Txs)))
	} else {
		for index := range reference.Txs {
			if reference.Txs[index] != candidate.Txs[index] {
				mismatches = append(mismatches, fmt.Sprintf("txs[%d]", index))
			}
		}
	}
	if reference.EventsSHA256 != candidate.EventsSHA256 {
		mismatches = append(mismatches, MismatchEvents)
	}
	if reference.ChangesetSHA256 != candidate.ChangesetSHA256 {
		mismatches = append(mismatches, MismatchChangeset)
	}
	if reference.ValidatorUpdatesSHA256 != candidate.ValidatorUpdatesSHA256 {
		mismatches = append(mismatches, MismatchValidatorUpdates)
	}
	if reference.ConsensusParamUpdatesSHA256 != candidate.ConsensusParamUpdatesSHA256 {
		mismatches = append(mismatches, MismatchConsensusParamUpdates)
	}
	return line, mismatches
}

type marshaler interface {
	Marshal() ([]byte, error)
}

// writeCount delimits an event group, so an event moved to the next group changes the hash.
func writeCount(hasher interface{ Write([]byte) (int, error) }, count int) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], uint64(count))
	_, _ = hasher.Write(encoded[:])
}

func writeMarshaled(hasher interface{ Write([]byte) (int, error) }, message marshaler) error {
	encoded, err := message.Marshal()
	if err != nil {
		return err
	}
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(encoded)))
	_, _ = hasher.Write(length[:])
	_, _ = hasher.Write(encoded)
	return nil
}
