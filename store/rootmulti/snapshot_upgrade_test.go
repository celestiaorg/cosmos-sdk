package rootmulti_test

import (
	"bytes"
	"io"
	"testing"

	dbm "github.com/cosmos/cosmos-db"
	protoio "github.com/cosmos/gogoproto/io"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/log"
	"cosmossdk.io/store/metrics"
	"cosmossdk.io/store/rootmulti"
	"cosmossdk.io/store/snapshots"
	snapshottypes "cosmossdk.io/store/snapshots/types"
	"cosmossdk.io/store/types"
)

// newUpgradeStore mounts an IAVL store for each name and loads the latest version with upgrades.
func newUpgradeStore(t *testing.T, db dbm.DB, upgrades *types.StoreUpgrades, names ...string) *rootmulti.Store {
	t.Helper()
	ms := rootmulti.NewStore(db, log.NewNopLogger(), metrics.NewNoOpMetrics())
	for _, name := range names {
		ms.MountStoreWithDB(types.NewKVStoreKey(name), types.StoreTypeIAVL, nil)
	}
	require.NoError(t, ms.LoadLatestVersionAndUpgrade(upgrades))
	return ms
}

func setAndCommit(t *testing.T, ms *rootmulti.Store, kv map[string]string) types.CommitID {
	t.Helper()
	for name, value := range kv {
		ms.GetCommitKVStore(ms.StoreKeysByName()[name]).Set([]byte("k"), []byte(value))
	}
	return ms.Commit()
}

func snapshotReader(t *testing.T, ms *rootmulti.Store, height uint64) protoio.Reader {
	t.Helper()
	chunks := make(chan io.ReadCloser, 100)
	go func() {
		w := snapshots.NewStreamWriter(chunks)
		defer w.Close()
		require.NoError(t, ms.Snapshot(height, w))
	}()
	r, err := snapshots.NewStreamReader(chunks)
	require.NoError(t, err)
	return r
}

func storeNames(info *types.CommitInfo) []string {
	names := make([]string, 0, len(info.StoreInfos))
	for _, si := range info.StoreInfos {
		names = append(names, si.Name)
	}
	return names
}

// TestMultistoreRestore_AcrossStoreUpgrade restores a snapshot taken at the last height
// before an upgrade that removes one store and adds another. The restored node must match
// the snapshot's app hash at that height and a node that ran the upgrade at the next height.
func TestMultistoreRestore_AcrossStoreUpgrade(t *testing.T) {
	// Before the upgrade: stores "keep" and "removed", committed up to height 3.
	sourceDB := dbm.NewMemDB()
	source := newUpgradeStore(t, sourceDB, nil, "keep", "removed")
	for i := 0; i < 3; i++ {
		setAndCommit(t, source, map[string]string{"keep": string(rune('a' + i)), "removed": string(rune('x' + i))})
	}
	height := uint64(source.LastCommitID().Version)
	sourceID := source.LastCommitID()

	// A node that ran the upgrade: it deletes "removed" and adds "added" at height 4.
	upgraded := newUpgradeStore(t, sourceDB,
		&types.StoreUpgrades{Added: []string{"added"}, Deleted: []string{"removed"}},
		"keep", "removed", "added")
	next := map[string]string{"keep": "next", "added": "new"}
	wantNext := setAndCommit(t, upgraded, next)

	// A fresh node running the upgraded binary restores the height 3 snapshot.
	targetDB := dbm.NewMemDB()
	target := newUpgradeStore(t, targetDB, nil, "keep", "added")
	_, err := target.Restore(height, snapshottypes.CurrentFormat, snapshotReader(t, source, height))
	require.NoError(t, err)
	require.Equal(t, sourceID, target.LastCommitID(), "restored app hash must match the snapshot height")
	restoredInfo, err := target.GetCommitInfo(int64(height))
	require.NoError(t, err)
	require.Equal(t, []string{"keep", "removed"}, storeNames(restoredInfo))

	gotNext := setAndCommit(t, target, next)
	require.Equal(t, wantNext, gotNext, "restored node must match the upgraded node at the next height")
	nextInfo, err := target.GetCommitInfo(gotNext.Version)
	require.NoError(t, err)
	require.Equal(t, []string{"added", "keep"}, storeNames(nextInfo))
	require.NotContains(t, target.StoreKeysByName(), "removed")
}

// TestMultistoreRestore_UnmountedStoreName rejects an unmounted store name that could
// alias another store's key prefix.
func TestMultistoreRestore_UnmountedStoreName(t *testing.T) {
	target := newUpgradeStore(t, dbm.NewMemDB(), nil, "keep")
	var buf bytes.Buffer
	w := protoio.NewDelimitedWriter(&buf)
	require.NoError(t, w.WriteMsg(&snapshottypes.SnapshotItem{
		Item: &snapshottypes.SnapshotItem_Store{Store: &snapshottypes.SnapshotStoreItem{Name: "keep/alias"}},
	}))
	_, err := target.Restore(1, snapshottypes.CurrentFormat, protoio.NewDelimitedReader(&buf, 1<<20))
	require.ErrorContains(t, err, "keep/alias")
	require.NotContains(t, target.StoreKeysByName(), "keep/alias")
}

// TestMultistoreRestore_RemovedStoreSurvivesRestart restores a snapshot that holds a store the
// node no longer mounts, restarts before the next height, and checks the app hash still matches.
func TestMultistoreRestore_RemovedStoreSurvivesRestart(t *testing.T) {
	sourceDB := dbm.NewMemDB()
	source := newUpgradeStore(t, sourceDB, nil, "keep", "removed")
	setAndCommit(t, source, map[string]string{"keep": "a", "removed": "x"})
	height := uint64(source.LastCommitID().Version)
	sourceID := source.LastCommitID()

	upgraded := newUpgradeStore(t, sourceDB, &types.StoreUpgrades{Deleted: []string{"removed"}}, "keep", "removed")
	next := map[string]string{"keep": "next"}
	wantNext := setAndCommit(t, upgraded, next)

	targetDB := dbm.NewMemDB()
	target := newUpgradeStore(t, targetDB, nil, "keep")
	_, err := target.Restore(height, snapshottypes.CurrentFormat, snapshotReader(t, source, height))
	require.NoError(t, err)
	require.Equal(t, sourceID, target.LastCommitID())

	// A restart before the next height does not mount the removed store.
	restarted := newUpgradeStore(t, targetDB, nil, "keep")
	require.Equal(t, sourceID, restarted.LastCommitID())
	require.Equal(t, wantNext, setAndCommit(t, restarted, next))
}

// TestMultistoreRestore_FailedRestoreUnmounts checks that a failed restore leaves no store
// mounted for the snapshot, so a later restore is not affected by it.
func TestMultistoreRestore_FailedRestoreUnmounts(t *testing.T) {
	var buf bytes.Buffer
	w := protoio.NewDelimitedWriter(&buf)
	require.NoError(t, w.WriteMsg(&snapshottypes.SnapshotItem{
		Item: &snapshottypes.SnapshotItem_Store{Store: &snapshottypes.SnapshotStoreItem{Name: "removed"}},
	}))
	require.NoError(t, w.WriteMsg(&snapshottypes.SnapshotItem{
		Item: &snapshottypes.SnapshotItem_IAVL{IAVL: &snapshottypes.SnapshotIAVLItem{Key: []byte("k"), Version: -1}},
	}))

	target := newUpgradeStore(t, dbm.NewMemDB(), nil, "keep")
	_, err := target.Restore(1, snapshottypes.CurrentFormat, protoio.NewDelimitedReader(&buf, 1<<20))
	require.Error(t, err)
	require.NotContains(t, target.StoreKeysByName(), "removed")

	source := newUpgradeStore(t, dbm.NewMemDB(), nil, "keep")
	setAndCommit(t, source, map[string]string{"keep": "a"})
	_, err = target.Restore(1, snapshottypes.CurrentFormat, snapshotReader(t, source, 1))
	require.NoError(t, err)
	require.Equal(t, source.LastCommitID(), target.LastCommitID())
}
