package docs

import (
	"encoding/json"
	"fmt"
	"time"
)

// readdEvent is the part of readd's StreamEvent JSON that the source reads; int64 fields are JSON strings and bytes are base64.
type readdEvent struct {
	Height     int64            `json:"height,string"`
	BlockHash  []byte           `json:"block_hash"`
	AppHash    []byte           `json:"app_hash"`
	Time       time.Time        `json:"time"`
	HeightBody *readdHeightBody `json:"height_body"`
	Gap        *readdGap        `json:"gap"`
}

type readdHeightBody struct {
	WrittenUnits []readdUnit `json:"written_units"`
}

type readdUnit struct {
	Store  string `json:"store"`
	Prefix []byte `json:"prefix"`
}

type readdGap struct {
	ToHeight int64 `json:"to_height,string"`
}

// readdGone is the body of readd's 410 answer.
type readdGone struct {
	OldestHeight int64 `json:"oldest_height"`
}

// decodeReaddEvent turns the data of one SSE frame into a commit event.
// A height body gives a non-nil Written, empty when the block wrote nothing; a gap gives a Resync event at its last height.
// ok is false for a body the source did not ask for.
func decodeReaddEvent(data []byte) (event CommitEvent, ok bool, err error) {
	var decoded readdEvent
	if err := json.Unmarshal(data, &decoded); err != nil {
		return CommitEvent{}, false, fmt.Errorf("decode readd event: %w", err)
	}
	switch {
	case decoded.Gap != nil:
		return CommitEvent{Height: decoded.Gap.ToHeight, Resync: true}, true, nil
	case decoded.HeightBody != nil:
		written := make([]Dep, 0, len(decoded.HeightBody.WrittenUnits))
		for _, unit := range decoded.HeightBody.WrittenUnits {
			written = append(written, Dep(unit))
		}
		return CommitEvent{Height: decoded.Height, Time: decoded.Time, AppHash: decoded.AppHash, BlockHash: decoded.BlockHash, Written: written}, true, nil
	}
	return CommitEvent{}, false, nil
}
