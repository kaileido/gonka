// Command replayd replays blocks into a reference app and a candidate app and stops at the first height where their state differs.
// See replayd/README.md.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"

	"replayd/driver"
	"replayd/gonkaapp"
	"replayd/layout"
	"replayd/source"
	"replayd/source/rpc"
	"replayd/source/store"
)

// partialSuffix marks a snapshots copy that has not finished.
const partialSuffix = ".partial"

const (
	defaultSnapshotFormat = 3
	defaultInitialHeight  = 1
	projectedHeights      = 200_000
)

type flagValues struct {
	referenceHome  string
	candidateHome  string
	snapshotsDir   string
	snapshotHeight uint64
	snapshotFormat uint
	chainID        string
	initialHeight  int64
	count          int64
	out            string
	rpcURL         string
	blockstoreDir  string
}

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "replayd:", err)
		os.Exit(1)
	}
}

func parseFlags(args []string) (*flagValues, error) {
	values := &flagValues{}
	flags := flag.NewFlagSet("replayd", flag.ContinueOnError)
	flags.StringVar(&values.referenceHome, "reference-home", "", "home directory of the reference app (created if missing)")
	flags.StringVar(&values.candidateHome, "candidate-home", "", "home directory of the candidate app (created if missing)")
	flags.StringVar(&values.snapshotsDir, "snapshots", "", "snapshots directory (with metadata.db) copied into both homes before restoring")
	flags.Uint64Var(&values.snapshotHeight, "snapshot-height", 0, "height of the snapshot to restore; replay starts at the next height")
	flags.UintVar(&values.snapshotFormat, "snapshot-format", defaultSnapshotFormat, "format of the snapshot to restore")
	flags.StringVar(&values.chainID, "chain-id", "", "chain ID")
	flags.Int64Var(&values.initialHeight, "initial-height", defaultInitialHeight, "initial height of the chain")
	flags.Int64Var(&values.count, "count", 0, "number of heights to replay")
	flags.StringVar(&values.out, "out", "", "output directory for "+layout.LinesFile+", "+layout.MessageIndexFile+" and "+layout.DivergenceDir+"/; a run that finds earlier output continues it")
	flags.StringVar(&values.rpcURL, "rpc", "", "CometBFT RPC URL used as the block source")
	flags.StringVar(&values.blockstoreDir, "blockstore", "", "data directory holding blockstore.db and state.db, opened read-only")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	for name, value := range map[string]string{"reference-home": values.referenceHome, "candidate-home": values.candidateHome, "chain-id": values.chainID, "out": values.out} {
		if value == "" {
			return nil, fmt.Errorf("--%s is required", name)
		}
	}
	if values.count <= 0 {
		return nil, errors.New("--count must be positive")
	}
	if values.snapshotFormat > math.MaxUint32 {
		return nil, fmt.Errorf("--snapshot-format %d does not fit in 32 bits", values.snapshotFormat)
	}
	if values.snapshotHeight > math.MaxInt64 {
		return nil, fmt.Errorf("--snapshot-height %d is not a valid height", values.snapshotHeight)
	}
	if (values.rpcURL == "") == (values.blockstoreDir == "") {
		return nil, errors.New("give exactly one of --rpc and --blockstore")
	}
	return values, nil
}

func openSource(values *flagValues) (source.BlockSource, func() error, error) {
	if values.rpcURL != "" {
		blocks, err := rpc.New(values.rpcURL)
		return blocks, func() error { return nil }, err
	}
	blocks, err := store.Open(values.blockstoreDir)
	if err != nil {
		return nil, nil, err
	}
	return blocks, blocks.Close, nil
}

// openHome opens an app at home, first copying the snapshots into a fresh home, and restores the snapshot when the app is empty.
func openHome(values *flagValues, home string) (*gonkaapp.App, error) {
	homeSnapshots := gonkaapp.SnapshotsDir(home)
	if _, statErr := os.Stat(homeSnapshots); values.snapshotsDir != "" && errors.Is(statErr, os.ErrNotExist) {
		if err := copySnapshots(values.snapshotsDir, homeSnapshots); err != nil {
			return nil, err
		}
	}
	app, err := gonkaapp.Open(gonkaapp.Options{Home: home, ChainID: values.chainID})
	if err != nil {
		return nil, err
	}
	if height, _ := app.LastCommit(); height == 0 {
		if err := app.RestoreSnapshot(values.snapshotHeight, uint32(values.snapshotFormat)); err != nil {
			return nil, errors.Join(err, app.Close())
		}
	}
	return app, nil
}

func run(args []string, logs io.Writer) error {
	values, err := parseFlags(args)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(values.out, layout.DirPerm); err != nil {
		return fmt.Errorf("create %s: %w", values.out, err)
	}
	if err := refuseAfterDivergence(values.out); err != nil {
		return err
	}
	blocks, closeSource, err := openSource(values)
	if err != nil {
		return err
	}
	defer func() { _ = closeSource() }()
	reference, err := openHome(values, values.referenceHome)
	if err != nil {
		return fmt.Errorf("reference home: %w", err)
	}
	defer func() { _ = reference.Close() }()
	candidate, err := openHome(values, values.candidateHome)
	if err != nil {
		return fmt.Errorf("candidate home: %w", err)
	}
	defer func() { _ = candidate.Close() }()
	referenceHeight, referenceHash := reference.LastCommit()
	candidateHeight, candidateHash := candidate.LastCommit()
	if referenceHeight != candidateHeight || !bytes.Equal(referenceHash, candidateHash) {
		return fmt.Errorf("homes differ: reference %d/%X, candidate %d/%X; after a divergence or a failed commit restore both homes from the snapshot and use a new --out", referenceHeight, referenceHash, candidateHeight, candidateHash)
	}
	lines, err := openLines(filepath.Join(values.out, layout.LinesFile), referenceHeight, int64(values.snapshotHeight))
	if err != nil {
		return err
	}
	defer func() { _ = lines.Close() }()
	indexPath := filepath.Join(values.out, layout.MessageIndexFile)
	index, err := openIndex(indexPath, referenceHeight, int64(values.snapshotHeight))
	if err != nil {
		return err
	}
	started := time.Now()
	result, runErr := driver.Run(driver.Config{
		Source: blocks, Reference: reference, Candidate: candidate,
		InitialHeight: values.initialHeight, StartHeight: referenceHeight + 1, Count: values.count,
		Lines: lines, OutDir: values.out, Index: index, Decode: reference.TxDecoder(),
	})
	elapsed := time.Since(started)
	if err := index.WriteFile(indexPath); err != nil {
		return err
	}
	reportRate(logs, result, elapsed)
	if runErr != nil {
		return runErr
	}
	if result.Divergence != nil {
		divergence := result.Divergence
		if divergence.First == nil {
			return fmt.Errorf("divergence at height %d (%v): the store writes are equal; bundle in %s", divergence.Height, divergence.Mismatches, divergence.BundleDir)
		}
		return fmt.Errorf("divergence at height %d (%v): first differing store %q key %s; bundle in %s",
			divergence.Height, divergence.Mismatches, divergence.First.Store, divergence.First.Key, divergence.BundleDir)
	}
	return nil
}

func reportRate(logs io.Writer, result *driver.Result, elapsed time.Duration) {
	if result == nil || result.Replayed == 0 {
		return
	}
	rate := float64(result.Replayed) / elapsed.Seconds()
	projected := time.Duration(projectedHeights/rate) * time.Second
	_, _ = fmt.Fprintf(logs, "replayed %d heights in %s: %.2f heights/s, %d heights would take %s\n", result.Replayed, elapsed.Round(time.Millisecond), rate, projectedHeights, projected)
}
