package rootmulti_test

import (
	"bytes"
	"io"
	"testing"

	dbm "github.com/cosmos/cosmos-db"
	protoio "github.com/cosmos/gogoproto/io"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/log"
	"cosmossdk.io/store/iavl"
	"cosmossdk.io/store/metrics"
	"cosmossdk.io/store/rootmulti"
	"cosmossdk.io/store/snapshots"
	snapshottypes "cosmossdk.io/store/snapshots/types"
	"cosmossdk.io/store/types"
)

// newUpgradeStore mounts an IAVL store for each name, sets the restore upgrades and
// loads the latest version with upgrades.
func newUpgradeStore(t *testing.T, db dbm.DB, upgrades, restore *types.StoreUpgrades, names ...string) *rootmulti.Store {
	t.Helper()
	ms := rootmulti.NewStore(db, log.NewNopLogger(), metrics.NewNoOpMetrics())
	for _, name := range names {
		ms.MountStoreWithDB(types.NewKVStoreKey(name), types.StoreTypeIAVL, nil)
	}
	ms.SetRestoreStoreUpgrades(restore)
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

// upgradeFixture is a chain at height 3 with stores "keep" and "removed", and the
// app hash at height 4 of a node that ran an upgrade deleting "removed" and adding "added".
type upgradeFixture struct {
	source   *rootmulti.Store
	height   uint64
	sourceID types.CommitID
	next     map[string]string
	wantNext types.CommitID
	restore  *types.StoreUpgrades
}

func newUpgradeFixture(t *testing.T) upgradeFixture {
	t.Helper()
	sourceDB := dbm.NewMemDB()
	source := newUpgradeStore(t, sourceDB, nil, nil, "keep", "removed")
	for i := 0; i < 3; i++ {
		setAndCommit(t, source, map[string]string{"keep": string(rune('a' + i)), "removed": string(rune('x' + i))})
	}
	upgrades := &types.StoreUpgrades{Added: []string{"added"}, Deleted: []string{"removed"}}
	upgraded := newUpgradeStore(t, sourceDB, upgrades, nil, "keep", "removed", "added")
	next := map[string]string{"keep": "next", "added": "new"}
	return upgradeFixture{
		source:   source,
		height:   uint64(source.LastCommitID().Version),
		sourceID: source.LastCommitID(),
		next:     next,
		wantNext: setAndCommit(t, upgraded, next),
		restore:  upgrades,
	}
}

// TestMultistoreRestore_AcrossStoreUpgrade restores a snapshot taken at the last height
// before an upgrade that removes one store and adds another. The restored node must match
// the snapshot's app hash at that height and a node that ran the upgrade at the next height.
func TestMultistoreRestore_AcrossStoreUpgrade(t *testing.T) {
	f := newUpgradeFixture(t)

	target := newUpgradeStore(t, dbm.NewMemDB(), nil, f.restore, "keep", "added")
	_, err := target.Restore(f.height, snapshottypes.CurrentFormat, snapshotReader(t, f.source, f.height))
	require.NoError(t, err)
	require.Equal(t, f.sourceID, target.LastCommitID(), "restored app hash must match the snapshot height")
	restoredInfo, err := target.GetCommitInfo(int64(f.height))
	require.NoError(t, err)
	require.Equal(t, []string{"keep", "removed"}, storeNames(restoredInfo))

	gotNext := setAndCommit(t, target, f.next)
	require.Equal(t, f.wantNext, gotNext, "restored node must match the upgraded node at the next height")
	nextInfo, err := target.GetCommitInfo(gotNext.Version)
	require.NoError(t, err)
	require.Equal(t, []string{"added", "keep"}, storeNames(nextInfo))
	require.NotContains(t, target.StoreKeysByName(), "removed")
}

// TestMultistoreRestore_RestartBeforeNextHeight restarts a restored node before it commits
// the next height. It must load and then match the upgraded node.
func TestMultistoreRestore_RestartBeforeNextHeight(t *testing.T) {
	f := newUpgradeFixture(t)

	targetDB := dbm.NewMemDB()
	target := newUpgradeStore(t, targetDB, nil, f.restore, "keep", "added")
	_, err := target.Restore(f.height, snapshottypes.CurrentFormat, snapshotReader(t, f.source, f.height))
	require.NoError(t, err)

	restarted := newUpgradeStore(t, targetDB, nil, f.restore, "keep", "added")
	require.Equal(t, f.sourceID, restarted.LastCommitID())
	require.Equal(t, f.wantNext, setAndCommit(t, restarted, f.next))

	// After the next height the restore upgrades no longer apply.
	again := newUpgradeStore(t, targetDB, nil, f.restore, "keep", "added")
	require.Equal(t, f.wantNext, again.LastCommitID())
}

// TestMultistoreRestore_UnlistedStoresRejected keeps the old behavior for stores the
// restore upgrades do not list: the restore fails and mounts nothing.
func TestMultistoreRestore_UnlistedStoresRejected(t *testing.T) {
	f := newUpgradeFixture(t)

	// The snapshot holds "removed", which is not listed as deleted.
	target := newUpgradeStore(t, dbm.NewMemDB(), nil, &types.StoreUpgrades{Added: []string{"added"}}, "keep", "added")
	_, err := target.Restore(f.height, snapshottypes.CurrentFormat, snapshotReader(t, f.source, f.height))
	require.ErrorContains(t, err, `cannot import into non-IAVL store "removed"`)
	require.NotContains(t, target.StoreKeysByName(), "removed")

	// The snapshot lacks "added", which is not listed as added.
	target = newUpgradeStore(t, dbm.NewMemDB(), nil, &types.StoreUpgrades{Deleted: []string{"removed"}}, "keep", "added")
	_, err = target.Restore(f.height, snapshottypes.CurrentFormat, snapshotReader(t, f.source, f.height))
	require.ErrorContains(t, err, "added")
}

// TestMultistoreRestore_AddedStoreMustBeEmpty rejects a restore when a store the upgrade
// adds already holds data, for example from an earlier failed restore.
func TestMultistoreRestore_AddedStoreMustBeEmpty(t *testing.T) {
	f := newUpgradeFixture(t)

	targetDB := dbm.NewMemDB()
	key := types.NewKVStoreKey("added")
	poison, err := iavl.LoadStore(dbm.NewPrefixDB(targetDB, []byte("s/k:added/")), log.NewNopLogger(), key, types.CommitID{}, 0, false, metrics.NewNoOpMetrics())
	require.NoError(t, err)
	poison.Set([]byte("k"), []byte("poison"))
	poison.Commit()

	target := newUpgradeStore(t, targetDB, nil, f.restore, "keep", "added")
	_, err = target.Restore(f.height, snapshottypes.CurrentFormat, snapshotReader(t, f.source, f.height))
	require.ErrorContains(t, err, `store "added" is not empty`)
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

	target := newUpgradeStore(t, dbm.NewMemDB(), nil, &types.StoreUpgrades{Deleted: []string{"removed"}}, "keep")
	_, err := target.Restore(1, snapshottypes.CurrentFormat, protoio.NewDelimitedReader(&buf, 1<<20))
	require.Error(t, err)
	require.NotContains(t, target.StoreKeysByName(), "removed")

	source := newUpgradeStore(t, dbm.NewMemDB(), nil, nil, "keep")
	setAndCommit(t, source, map[string]string{"keep": "a"})
	_, err = target.Restore(1, snapshottypes.CurrentFormat, snapshotReader(t, source, 1))
	require.NoError(t, err)
	require.Equal(t, source.LastCommitID(), target.LastCommitID())
}

// TestMultistoreLoad_RestoreUpgradesNeedRestore checks that the restore upgrades only change
// how a node loads after it restored a snapshot. A node that did not restore keeps the old error.
func TestMultistoreLoad_RestoreUpgradesNeedRestore(t *testing.T) {
	db := dbm.NewMemDB()
	source := newUpgradeStore(t, db, nil, nil, "keep", "removed")
	setAndCommit(t, source, map[string]string{"keep": "a", "removed": "x"})

	ms := rootmulti.NewStore(db, log.NewNopLogger(), metrics.NewNoOpMetrics())
	ms.MountStoreWithDB(types.NewKVStoreKey("keep"), types.StoreTypeIAVL, nil)
	ms.MountStoreWithDB(types.NewKVStoreKey("added"), types.StoreTypeIAVL, nil)
	ms.SetRestoreStoreUpgrades(&types.StoreUpgrades{Added: []string{"added"}, Deleted: []string{"removed"}})
	require.ErrorContains(t, ms.LoadLatestVersion(), "version of store added mismatch")
}

// TestMultistoreRestore_DeletedStoreStillMounted restores into a node that still mounts the
// store the upgrade deletes, which the upgrade store loader supports.
func TestMultistoreRestore_DeletedStoreStillMounted(t *testing.T) {
	f := newUpgradeFixture(t)

	target := newUpgradeStore(t, dbm.NewMemDB(), nil, f.restore, "keep", "removed", "added")
	_, err := target.Restore(f.height, snapshottypes.CurrentFormat, snapshotReader(t, f.source, f.height))
	require.NoError(t, err)
	require.Equal(t, f.sourceID, target.LastCommitID())
	require.Equal(t, f.wantNext, setAndCommit(t, target, f.next))
}
