package rpc

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/crypto/ed25519"
	cmtjson "github.com/cometbft/cometbft/libs/json"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	ctypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"

	"replayd/compare"
)

type rpcRequest struct {
	ID     json.RawMessage   `json:"id"`
	Method string            `json:"method"`
	Params map[string]string `json:"params"`
}

type handlerTransport struct{ handler http.Handler }

func (transport handlerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	transport.handler.ServeHTTP(recorder, request)
	return recorder.Result(), nil
}

func newSource(t *testing.T, block *cmttypes.Block, results *ctypes.ResultBlockResults, seen *[]string) *Source {
	t.Helper()
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var call rpcRequest
		if err := json.Unmarshal(body, &call); err != nil {
			t.Errorf("bad request %s: %v", body, err)
			return
		}
		*seen = append(*seen, call.Method+":"+call.Params["height"])
		var result []byte
		switch call.Method {
		case "block":
			result, err = cmtjson.Marshal(&ctypes.ResultBlock{Block: block})
		case "block_results":
			result, err = cmtjson.Marshal(results)
		default:
			t.Errorf("unexpected method %s", call.Method)
			return
		}
		if err != nil {
			t.Error(err)
			return
		}
		envelope, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": json.RawMessage(result)})
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write(envelope)
	})
	client, err := rpchttp.NewWithClient("http://rpc.test", websocketEndpoint, &http.Client{Transport: handlerTransport{handler: handler}})
	if err != nil {
		t.Fatal(err)
	}
	return &Source{client: client}
}

// Test flow:
// 1. Serve a recorded block and block results through an in-memory HTTP transport.
// 2. Ask the Source for height 7; it returns the block with the same hash and a FinalizeBlock response built from the results.
// 3. The server saw only the block and block_results methods.
func TestSourceReadsBlockAndResults(t *testing.T) {
	block := cmttypes.MakeBlock(7, []cmttypes.Tx{[]byte("tx")}, &cmttypes.Commit{}, nil)
	block.Time = time.Unix(7, 0).UTC()
	block.ValidatorsHash = make([]byte, 32)
	block.AppHash = []byte{4, 5}
	results := &ctypes.ResultBlockResults{
		Height:              7,
		TxsResults:          []*abci.ExecTxResult{{Code: 3, GasWanted: 9, GasUsed: 8, Data: []byte("d")}},
		FinalizeBlockEvents: []abci.Event{{Type: "e"}},
		AppHash:             []byte{1, 2, 3},
	}
	var seen []string
	source := newSource(t, block, results, &seen)
	gotBlock, err := source.Block(7)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBlock.Hash()) != string(block.Hash()) || gotBlock.Height != 7 {
		t.Fatalf("block mismatch: %v", gotBlock.Header)
	}
	response, err := source.Results(7)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.TxResults) != 1 || response.TxResults[0].Code != 3 || response.TxResults[0].GasUsed != 8 || string(response.AppHash) != string([]byte{1, 2, 3}) || len(response.Events) != 1 {
		t.Fatalf("results mismatch: %+v", response)
	}
	if len(seen) != 2 || seen[0] != "block:7" || seen[1] != "block_results:7" {
		t.Fatalf("methods seen: %v", seen)
	}
}

// Test flow:
// 1. Serve block results that carry block events, tx events with indexed attributes, a log, an info, a codespace, validator updates and consensus param updates.
// 2. Read them through the Source and summarize them next to the original response.
// 3. Every hash of the summaries is equal, so the JSON round trip loses nothing that the chain check compares.
func TestResultsSurviveTheJSONRoundTrip(t *testing.T) {
	params := cmttypes.DefaultConsensusParams().ToProto()
	params.Block.MaxBytes, params.Block.MaxGas = 100, -1
	original := &abci.ResponseFinalizeBlock{
		Events: []abci.Event{{Type: "block", Attributes: []abci.EventAttribute{{Key: "k", Value: "v", Index: true}}}},
		TxResults: []*abci.ExecTxResult{{
			Code: 5, Codespace: "sdk", Log: "failed: out of gas", Info: "info", GasWanted: 9, GasUsed: 8, Data: []byte{0, 1, 2},
			Events: []abci.Event{{Type: "transfer", Attributes: []abci.EventAttribute{{Key: "amount", Value: "10ngonka", Index: true}, {Key: "memo", Value: "", Index: false}}}},
		}},
		ValidatorUpdates:      []abci.ValidatorUpdate{cmttypes.TM2PB.ValidatorUpdate(cmttypes.NewValidator(ed25519.GenPrivKeyFromSecret([]byte("rpc test key")).PubKey(), 7))},
		ConsensusParamUpdates: &params,
		AppHash:               []byte{4, 5},
	}
	block := cmttypes.MakeBlock(7, nil, &cmttypes.Commit{}, nil)
	block.ValidatorsHash = make([]byte, 32)
	results := &ctypes.ResultBlockResults{
		Height:                7,
		TxsResults:            original.TxResults,
		FinalizeBlockEvents:   original.Events,
		ValidatorUpdates:      original.ValidatorUpdates,
		ConsensusParamUpdates: original.ConsensusParamUpdates,
		AppHash:               original.AppHash,
	}
	var seen []string
	source := newSource(t, block, results, &seen)
	response, err := source.Results(7)
	if err != nil {
		t.Fatal(err)
	}
	want, err := compare.Summarize(original, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := compare.Summarize(response, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, mismatches := compare.Compare(7, want, got); len(mismatches) != 0 {
		t.Fatalf("the round trip changed %v", mismatches)
	}
}
