// DejaVu - Data snapshot and sync.
// Copyright (c) 2022-present, b3log.org
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package dejavu

import (
	"errors"
	"github.com/siyuan-note/dejavu/symerge"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/siyuan-note/dejavu/cloud"
)

const blockMergeTestPath = "/20260101000000-docaaaa.sy"

// blockMergeTestDoc 生成一个文档，blocks 中每项为 "块 ID 后缀:文本"。
func blockMergeTestDoc(blocks ...string) string {
	var children []string
	for _, block := range blocks {
		suffix, text, _ := strings.Cut(block, ":")
		id := "20260101000001-" + suffix
		children = append(children, `{"ID":"`+id+`","Type":"NodeParagraph","Properties":{"id":"`+id+
			`","updated":"20260101000001"},"Children":[{"Type":"NodeText","Data":"`+text+`"}]}`)
	}
	return `{"ID":"20260101000000-docaaaa","Spec":"1","Type":"NodeDocument","Properties":{"id":"20260101000000-docaaaa","title":"doc","type":"doc","updated":"20260101000000"},"Children":[` +
		strings.Join(children, ",") + `]}`
}

// newBlockMergeTestRepos 返回两个已同步同一文档的设备。
func newBlockMergeTestRepos(t *testing.T, doc string) (a, b *Repo) {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "cloud")
	a = newAssetTestRepo(t, root, remote, "a", false)
	b = newAssetTestRepo(t, root, remote, "b", false)
	writeAssetTestFile(t, a, blockMergeTestPath, doc, 2)
	syncAssetTestRepo(t, a)
	syncAssetTestRepo(t, b)
	requireSyncText(t, b, blockMergeTestPath, doc)
	return
}

func syncBlockMergeTestRepo(t *testing.T, repo *Repo) *MergeResult {
	t.Helper()
	if _, err := repo.Index("edit", true, nil); err != nil {
		t.Fatal(err)
	}
	result, _, err := repo.Sync(nil)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func readBlockMergeTestDoc(t *testing.T, repo *Repo) string {
	t.Helper()
	data, err := os.ReadFile(repo.absPath(blockMergeTestPath))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func requireBlockMergeTestHistory(t *testing.T, repo *Repo, want string) {
	t.Helper()
	history, err := filepath.Glob(filepath.Join(repo.HistoryPath, "*-sync", blockMergeTestPath))
	if err != nil || len(history) != 1 {
		t.Fatalf("history %v: %v", history, err)
	}
	if raw, err := os.ReadFile(history[0]); err != nil || string(raw) != want {
		t.Fatalf("history = %q, %v", raw, err)
	}
}

func TestSyncBlockMergeDifferentBlocks(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "asset-downloads", true: "legacy"}[legacy], func(t *testing.T) {
			a, b := newBlockMergeTestRepos(t, blockMergeTestDoc("b1:one", "b2:two", "b3:three"))
			if legacy {
				a.assetDownloads, b.assetDownloads = nil, nil
			}
			cloudDoc := blockMergeTestDoc("b1:one from a", "b2:two", "b3:three")
			localDoc := blockMergeTestDoc("b1:one", "b2:two", "b3:three from b")
			writeAssetTestFile(t, a, blockMergeTestPath, cloudDoc, 3)
			writeAssetTestFile(t, b, blockMergeTestPath, localDoc, 4)
			syncBlockMergeTestRepo(t, a)
			if _, err := b.Index("edit", true, nil); err != nil {
				t.Fatal(err)
			}
			local := assetTestFile(t, b, blockMergeTestPath)

			result := syncBlockMergeTestRepo(t, b)
			if 0 != result.ConflictCount() || 0 != len(result.ConflictCopyFiles()) {
				t.Fatalf("lossless block merge reported a conflict: %+v", result)
			}
			if 1 != len(result.Upserts) || blockMergeTestPath != result.Upserts[0].Path {
				t.Fatalf("merged document was not reported as changed: %+v", result.Upserts)
			}
			want := blockMergeTestDoc("b1:one from a", "b2:two", "b3:three from b")
			requireSyncText(t, b, blockMergeTestPath, want)
			// 云端版本进入同步历史，合并前的本地版本仍可从仓库读取
			requireBlockMergeTestHistory(t, b, cloudDoc)
			if data, err := b.openFile(local); err != nil || string(data) != localDoc {
				t.Fatalf("local version before merge is not recoverable: %q, %v", data, err)
			}
			if merged := assetTestFile(t, b, blockMergeTestPath); merged.ID != result.Upserts[0].ID {
				t.Fatalf("latest index does not hold the merged document: %+v", merged)
			}

			if result = syncBlockMergeTestRepo(t, a); 0 != result.ConflictCount() {
				t.Fatalf("unexpected conflict on the other device: %+v", result)
			}
			requireSyncText(t, a, blockMergeTestPath, want)
			if result = syncBlockMergeTestRepo(t, b); result.DataChanged() {
				t.Fatalf("merged document did not settle: %+v", result)
			}
			requireSyncText(t, b, blockMergeTestPath, want)
		})
	}
}

func TestSyncBlockMergeSameBlockLocalWins(t *testing.T) {
	a, b := newBlockMergeTestRepos(t, blockMergeTestDoc("b1:one", "b2:two", "b3:three"))
	cloudDoc := blockMergeTestDoc("b1:one from a", "b2:two from a", "b3:three")
	writeAssetTestFile(t, a, blockMergeTestPath, cloudDoc, 3)
	writeAssetTestFile(t, b, blockMergeTestPath, blockMergeTestDoc("b1:one", "b2:two from b", "b3:three from b"), 4)
	syncBlockMergeTestRepo(t, a)
	cloudFile := assetTestFile(t, a, blockMergeTestPath)

	result := syncBlockMergeTestRepo(t, b)
	if 1 != result.ConflictCount() || 1 != len(result.ConflictDetails) {
		t.Fatalf("lossy block merge did not report the conflict: %+v", result)
	}
	detail := result.ConflictDetails[0]
	if blockMergeTestPath != detail.Path || ConflictTypeLocalUpsertCloudUpsert != detail.Type || ConflictSideLocal != detail.Winner {
		t.Fatalf("unexpected conflict detail: %+v", detail)
	}
	copies := result.ConflictCopyFiles()
	if 1 != len(copies) || cloudFile.ID != copies[0].ID || 1 != len(result.Conflicts) || cloudFile.ID != result.Conflicts[0].ID {
		t.Fatalf("conflict copy is not the cloud version: %+v", result)
	}
	// 同一个块采用本地修改，其他块的修改都保留
	want := blockMergeTestDoc("b1:one from a", "b2:two from b", "b3:three from b")
	requireSyncText(t, b, blockMergeTestPath, want)
	requireBlockMergeTestHistory(t, b, cloudDoc)

	syncBlockMergeTestRepo(t, a)
	requireSyncText(t, a, blockMergeTestPath, want)
}

func TestSyncBlockMergeUnparseableKeepsFileConflict(t *testing.T) {
	tests := []struct{ name, cloud, local string }{
		{name: "both", cloud: "not json from a", local: "not json from b"},
		{name: "cloud", cloud: "not json from a", local: blockMergeTestDoc("b1:one", "b2:two from b")},
		{name: "local", cloud: blockMergeTestDoc("b1:one from a", "b2:two"), local: "not json from b"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a, b := newBlockMergeTestRepos(t, blockMergeTestDoc("b1:one", "b2:two"))
			writeAssetTestFile(t, a, blockMergeTestPath, test.cloud, 3)
			writeAssetTestFile(t, b, blockMergeTestPath, test.local, 4)
			syncBlockMergeTestRepo(t, a)
			cloudFile := assetTestFile(t, a, blockMergeTestPath)

			result := syncBlockMergeTestRepo(t, b)
			copies := result.ConflictCopyFiles()
			if 1 != result.ConflictCount() || 1 != len(copies) || cloudFile.ID != copies[0].ID || 0 != len(result.Upserts) {
				t.Fatalf("unexpected merge result: %+v", result)
			}
			requireSyncText(t, b, blockMergeTestPath, test.local)
			requireBlockMergeTestHistory(t, b, test.cloud)
			syncBlockMergeTestRepo(t, a)
			requireSyncText(t, a, blockMergeTestPath, test.local)
		})
	}
}

func TestSyncBlockMergeKeepsEditOfRemovedBlock(t *testing.T) {
	tests := []struct{ name, cloud, local, want string }{
		{name: "cloud removed", cloud: blockMergeTestDoc("b1:one", "b3:three"), local: blockMergeTestDoc("b1:one", "b2:two from b", "b3:three"),
			want: blockMergeTestDoc("b1:one", "b2:two from b", "b3:three")},
		{name: "local removed", cloud: blockMergeTestDoc("b1:one", "b2:two from a", "b3:three"), local: blockMergeTestDoc("b1:one", "b3:three"),
			want: blockMergeTestDoc("b1:one", "b2:two from a", "b3:three")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a, b := newBlockMergeTestRepos(t, blockMergeTestDoc("b1:one", "b2:two", "b3:three"))
			writeAssetTestFile(t, a, blockMergeTestPath, test.cloud, 3)
			writeAssetTestFile(t, b, blockMergeTestPath, test.local, 4)
			syncBlockMergeTestRepo(t, a)

			syncBlockMergeTestRepo(t, b)
			requireSyncText(t, b, blockMergeTestPath, test.want)
			syncBlockMergeTestRepo(t, a)
			requireSyncText(t, a, blockMergeTestPath, test.want)
		})
	}
}

func TestSyncBlockMergeOlderLocalKeepsBothEdits(t *testing.T) {
	a, b := newBlockMergeTestRepos(t, blockMergeTestDoc("b1:one", "b2:two", "b3:three"))
	localDoc := blockMergeTestDoc("b1:one", "b2:two from b", "b3:three from b")
	writeAssetTestFile(t, b, blockMergeTestPath, localDoc, 3)
	// 本地版本过旧时整文件策略采用云端版本，同一个块采用云端修改
	writeAssetTestFile(t, a, blockMergeTestPath, blockMergeTestDoc("b1:one from a", "b2:two from a", "b3:three"), 3+8*60)
	syncBlockMergeTestRepo(t, a)
	if _, err := b.Index("edit", true, nil); err != nil {
		t.Fatal(err)
	}
	local := assetTestFile(t, b, blockMergeTestPath)

	result := syncBlockMergeTestRepo(t, b)
	copies := result.ConflictCopyFiles()
	if 1 != result.ConflictCount() || ConflictSideCloud != result.ConflictDetails[0].Winner || 1 != len(copies) || local.ID != copies[0].ID {
		t.Fatalf("unexpected merge result: %+v", result)
	}
	want := blockMergeTestDoc("b1:one from a", "b2:two from a", "b3:three from b")
	requireSyncText(t, b, blockMergeTestPath, want)
	requireBlockMergeTestHistory(t, b, localDoc)
	syncBlockMergeTestRepo(t, a)
	requireSyncText(t, a, blockMergeTestPath, want)
}

func TestSyncBlockMergeWithCheckoutGuard(t *testing.T) {
	a, b := newBlockMergeTestRepos(t, blockMergeTestDoc("b1:one", "b2:two", "b3:three"))
	writeAssetTestFile(t, a, blockMergeTestPath, blockMergeTestDoc("b1:one from a", "b2:two", "b3:three"), 3)
	writeAssetTestFile(t, b, blockMergeTestPath, blockMergeTestDoc("b1:one", "b2:two", "b3:three from b"), 4)
	syncBlockMergeTestRepo(t, a)
	if _, err := b.Index("edit", true, nil); err != nil {
		t.Fatal(err)
	}
	prepared, applying, completed := false, false, 0
	b.SetCheckoutHooks(CheckoutHooks{Apply: func() error {
		applying = true
		if !prepared {
			// 准备期间保存的编辑先由复核索引纳入，再参与按块合并
			prepared = true
			writeAssetTestFile(t, b, blockMergeTestPath, blockMergeTestDoc("b1:one", "b2:two from b", "b3:three from b"), 5)
		}
		return nil
	}, Applied: func() {
		applying = false
		completed++
	}, Preflight: func(plan *CheckoutPlan) error {
		if 1 != len(plan.Upserts) || blockMergeTestPath != plan.Upserts[0].Path {
			t.Errorf("unexpected preflight plan: %+v", plan.Upserts)
		}
		return nil
	}})
	result, _, err := b.Sync(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !prepared || applying || 1 != completed || 0 != result.ConflictCount() {
		t.Fatalf("unexpected guarded merge: prepared=%v applying=%v completed=%d result=%+v", prepared, applying, completed, result)
	}
	want := blockMergeTestDoc("b1:one from a", "b2:two from b", "b3:three from b")
	requireSyncText(t, b, blockMergeTestPath, want)
	syncBlockMergeTestRepo(t, a)
	requireSyncText(t, a, blockMergeTestPath, want)
}

func TestSyncBlockMergeSkipsOnDemandDownloads(t *testing.T) {
	root := t.TempDir()
	remote := filepath.Join(root, "cloud")
	a := newAssetTestRepo(t, root, remote, "a", false)
	b := newAssetTestRepo(t, root, remote, "b", true)
	writeAssetTestFile(t, a, blockMergeTestPath, blockMergeTestDoc("b1:one", "b2:two"), 2)
	syncAssetTestRepo(t, a)
	syncAssetTestRepo(t, b)
	cloudDoc := blockMergeTestDoc("b1:one from a", "b2:two")
	localDoc := blockMergeTestDoc("b1:one", "b2:two from b")
	writeAssetTestFile(t, a, blockMergeTestPath, cloudDoc, 3)
	writeAssetTestFile(t, b, blockMergeTestPath, localDoc, 4)
	syncBlockMergeTestRepo(t, a)

	result := syncBlockMergeTestRepo(t, b)
	if 1 != result.ConflictCount() {
		t.Fatalf("unexpected merge result: %+v", result)
	}
	requireSyncText(t, b, blockMergeTestPath, localDoc)
	requireBlockMergeTestHistory(t, b, cloudDoc)
}

type blockMergeFailingCloud struct {
	cloud.Cloud
	fail bool
}

func (backend *blockMergeFailingCloud) UploadObject(path string, overwrite bool) (int64, error) {
	if backend.fail {
		return 0, errors.New("upload interrupted")
	}
	return backend.Cloud.UploadObject(path, overwrite)
}

func (backend *blockMergeFailingCloud) UploadBytes(path string, data []byte, overwrite bool) (int64, error) {
	if backend.fail {
		return 0, errors.New("upload interrupted")
	}
	return backend.Cloud.UploadBytes(path, data, overwrite)
}

func TestSyncBlockMergeInterruptedBeforePublishKeepsBothEdits(t *testing.T) {
	a, b := newBlockMergeTestRepos(t, blockMergeTestDoc("b1:one", "b2:two", "b3:three"))
	cloudDoc := blockMergeTestDoc("b1:one from a", "b2:two", "b3:three")
	localDoc := blockMergeTestDoc("b1:one", "b2:two", "b3:three from b")
	writeAssetTestFile(t, a, blockMergeTestPath, cloudDoc, 3)
	writeAssetTestFile(t, b, blockMergeTestPath, localDoc, 4)
	syncBlockMergeTestRepo(t, a)
	if _, err := b.Index("edit", true, nil); err != nil {
		t.Fatal(err)
	}
	local := assetTestFile(t, b, blockMergeTestPath)

	// 合并结果落盘并入库后，发布到云端前同步中断
	backend := &blockMergeFailingCloud{Cloud: b.cloud}
	b.cloud = backend
	b.SetCheckoutHooks(CheckoutHooks{Apply: func() error {
		backend.fail = true
		return nil
	}})
	if _, _, err := b.Sync(nil); err == nil {
		t.Fatal("interrupted sync succeeded")
	}
	want := blockMergeTestDoc("b1:one from a", "b2:two", "b3:three from b")
	requireSyncText(t, b, blockMergeTestPath, want)
	if merged := assetTestFile(t, b, blockMergeTestPath); merged.ID == local.ID {
		t.Fatal("latest index does not hold the merged document")
	}
	if data, err := b.openFile(local); err != nil || string(data) != localDoc {
		t.Fatalf("local version before merge is not recoverable: %q, %v", data, err)
	}
	// 同步点按现有流程前移到已应用的云端版本，重试时合并结果作为本地修改发布
	cloudLatest, err := a.Latest()
	if err != nil {
		t.Fatal(err)
	}
	if after := requireSyncBaseline(t, b); after.ID != cloudLatest.ID {
		t.Fatalf("unexpected sync point after interrupted sync: %s, cloud %s", after.ID, cloudLatest.ID)
	}
	requireSyncText(t, a, blockMergeTestPath, cloudDoc)

	backend.fail = false
	b.SetCheckoutHooks(CheckoutHooks{})
	if result := syncBlockMergeTestRepo(t, b); 0 != result.ConflictCount() {
		t.Fatalf("unexpected conflict on retry: %+v", result)
	}
	requireSyncText(t, b, blockMergeTestPath, want)
	syncBlockMergeTestRepo(t, a)
	requireSyncText(t, a, blockMergeTestPath, want)
}

// 合并结果已写入数据目录但尚未索引时进程中断：重启后它只是一次普通的本地修改，再次同步不丢任何一侧的编辑。
func TestSyncBlockMergeCrashAfterWriteKeepsBothEdits(t *testing.T) {
	baseDoc := blockMergeTestDoc("b1:one", "b2:two", "b3:three")
	a, b := newBlockMergeTestRepos(t, baseDoc)
	cloudDoc := blockMergeTestDoc("b1:one from a", "b2:two", "b3:three")
	localDoc := blockMergeTestDoc("b1:one", "b2:two", "b3:three from b")
	writeAssetTestFile(t, a, blockMergeTestPath, cloudDoc, 3)
	writeAssetTestFile(t, b, blockMergeTestPath, localDoc, 4)
	syncBlockMergeTestRepo(t, a)
	if _, err := b.Index("edit", true, nil); err != nil {
		t.Fatal(err)
	}

	// 模拟 writeBlockMerge 完成后、索引之前中断
	merged, lossy, ok := symerge.Merge([]byte(baseDoc), []byte(localDoc), []byte(cloudDoc))
	if !ok || lossy {
		t.Fatalf("merge: ok=%v lossy=%v", ok, lossy)
	}
	writeAssetTestFile(t, b, blockMergeTestPath, string(merged), 5)

	syncBlockMergeTestRepo(t, b)
	want := blockMergeTestDoc("b1:one from a", "b2:two", "b3:three from b")
	requireSyncText(t, b, blockMergeTestPath, want)
	// 云端版本仍可从同步历史找回
	requireBlockMergeTestHistory(t, b, cloudDoc)

	syncBlockMergeTestRepo(t, a)
	requireSyncText(t, a, blockMergeTestPath, want)
	if result := syncBlockMergeTestRepo(t, b); result.DataChanged() {
		t.Fatalf("document did not settle after recovery: %+v", result)
	}
}
