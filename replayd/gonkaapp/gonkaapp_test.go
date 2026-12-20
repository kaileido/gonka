package gonkaapp

import (
	"strings"
	"testing"
)

// Test flow:
// 1. Set each environment switch that changes consensus behaviour, one at a time.
// 2. Open refuses before building the app and the error names the variable.
func TestOpenRefusesConsensusEnvSwitches(t *testing.T) {
	for _, name := range []string{envTestNet, envExitAfterOne} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "true")
			_, err := Open(Options{Home: t.TempDir(), ChainID: "test-chain"})
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("want an error naming %s, got %v", name, err)
			}
		})
	}
}

// Test flow:
// 1. Open the app on an empty temporary home with the node's own base-app options.
// 2. Every persistent store has a change listener, because the capture hook records nothing from a store without one.
// 3. The app has committed nothing, so LastCommit reports height zero, and TakeChanges reports that nothing was recorded.
// 4. Close releases the stores.
func TestOpenBuildsAppOnEmptyHome(t *testing.T) {
	app, err := Open(Options{Home: t.TempDir(), ChainID: "test-chain"})
	if err != nil {
		t.Fatal(err)
	}
	if height, _ := app.LastCommit(); height != 0 {
		t.Fatalf("want height 0, got %d", height)
	}
	keys := persistentStoreKeys(app.app)
	if len(keys) == 0 {
		t.Fatal("the app has no persistent store")
	}
	for _, key := range keys {
		if !app.app.CommitMultiStore().ListeningEnabled(key) {
			t.Fatalf("store %s has no change listener", key.Name())
		}
	}
	if _, err := app.TakeChanges(); err == nil {
		t.Fatal("want an error before any commit")
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
}
