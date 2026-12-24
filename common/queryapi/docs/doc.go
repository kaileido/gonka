// Package docs holds the stored read documents of the public API: their types, the commit sources that say when the chain moved, height-pinned chain access and the HTTP serving of stored bytes.
// See common/queryapi/docs/README.md.
package docs

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"common/queryapi/v1compat"
)

// DocKind names one kind of document.
type DocKind string

const (
	KindEpochLatest       DocKind = "epoch.latest"
	KindEpochParticipants DocKind = "epoch.participants"
	KindParticipantsAll   DocKind = "participants.all"

	KindModels                 DocKind = "models.active"
	KindPricing                DocKind = "pricing"
	KindGovernanceModels       DocKind = "governance.models"
	KindGovernanceModelsLegacy DocKind = "governance.models-legacy"
	KindRestrictionsStatus     DocKind = "restrictions.status"
	KindRestrictionsExemptions DocKind = "restrictions.exemptions"
	KindBridgeAddresses        DocKind = "bridge.addresses"
	KindBLSEpoch               DocKind = "bls.epoch"
	KindPoCBatches             DocKind = "poc.batches"
)

// etagHashHexLength is how many hex characters of the body hash the ETag keeps.
const etagHashHexLength = 16

// DocKey identifies a document: its kind and the canonical argument, empty for a singleton.
type DocKey struct {
	Kind DocKind
	Arg  string
}

// Freshness says what makes a document stale.
type Freshness uint8

const (
	Static Freshness = iota
	Release
	Governance
	Epoch
	Block
	Immutable
)

// Doc is one built document: the encoded /v1 body and everything served with it.
// Source is the value NewDoc encoded; /v2 builds its body from it and nothing changes it.
type Doc struct {
	Key DocKey
	// Height is the block every chain read for this document was pinned to.
	Height    int64
	Epoch     uint64
	Freshness Freshness
	// Complete is false while an input is not yet available, for example the block after an epoch's creation height.
	Complete bool
	// V1 is the exact /v1 body, with the trailing newline Echo writes.
	V1     []byte
	V1Gzip []byte
	// ETag identifies the body alone, not the height, so a poller gets a 304 while the bytes are unchanged.
	ETag    string
	BuiltAt time.Time
	Source  any

	encodings [encodedVariants]encodedSlot
}

// encodedVariants is how many encodings of one document /v2 keeps: the plain one and the one with proof.
const encodedVariants = 2

// EncodedBody is one encoding of a document: the bytes and their gzip form.
type EncodedBody struct {
	JSON []byte
	Gzip []byte
}

type encodedSlot struct {
	once sync.Once
	body *EncodedBody
	err  error
}

// Encoded returns the encoding of variant, built by encode on first use and kept for the life of the document.
func (d *Doc) Encoded(variant int, encode func(*Doc) ([]byte, error)) (*EncodedBody, error) {
	slot := &d.encodings[variant]
	slot.once.Do(func() {
		body, err := encode(d)
		if err != nil {
			slot.err = err
			return
		}
		compressed, err := Compress(body)
		if err != nil {
			slot.err = err
			return
		}
		slot.body = &EncodedBody{JSON: body, Gzip: compressed}
	})
	return slot.body, slot.err
}

// Compress returns the gzip form of body.
func Compress(body []byte) ([]byte, error) {
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(body); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return compressed.Bytes(), nil
}

// Dep is a store prefix a document reads; a commit source that reports writes by prefix uses it to find dirty documents.
type Dep struct {
	Store  string
	Prefix []byte
}

// CommitEvent reports one committed height.
type CommitEvent struct {
	Height int64
	Time   time.Time
	// AppHash and BlockHash are empty when the source does not know them.
	AppHash   []byte
	BlockHash []byte
	// Written is nil when the source cannot say which prefixes changed; freshness classes decide then.
	Written []Dep
	// Resync means heights may have been missed: every document that is not immutable is stale.
	Resync bool
}

// NewDoc encodes value with v1compat.Encode, the encoder of every /v1 body, and precomputes the gzip form and the ETag.
func NewDoc(key DocKey, height int64, epoch uint64, freshness Freshness, complete bool, value any, builtAt time.Time) (*Doc, error) {
	body, err := v1compat.Encode(value)
	if err != nil {
		return nil, fmt.Errorf("encode %s document: %w", key.Kind, err)
	}
	compressed, err := Compress(body)
	if err != nil {
		return nil, fmt.Errorf("compress %s document: %w", key.Kind, err)
	}
	sum := sha256.Sum256(body)
	return &Doc{
		Key:       key,
		Height:    height,
		Epoch:     epoch,
		Freshness: freshness,
		Complete:  complete,
		V1:        body,
		V1Gzip:    compressed,
		ETag:      fmt.Sprintf(`"%s:%s"`, key.Kind, hex.EncodeToString(sum[:])[:etagHashHexLength]),
		BuiltAt:   builtAt,
		Source:    value,
	}, nil
}
