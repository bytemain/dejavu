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
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/siyuan-note/dejavu/entity"
	"github.com/siyuan-note/dejavu/symerge"
	"github.com/siyuan-note/dejavu/util"
	"github.com/siyuan-note/filelock"
	"github.com/siyuan-note/logging"
)

// syncBlockMerge 记录一个已按块合并并经正常索引入库的文档。
type syncBlockMerge struct {
	Merged *entity.File // 合并结果，由索引扫描数据目录得到
	Base   *entity.File // 上次同步的版本
	Local  *entity.File // 合并前的本地版本
	Cloud  *entity.File // 云端版本
	Winner syncFileWinner
	Lossy  bool // 两侧修改了同一个块，未采用一侧对该块的修改不在合并结果中
}

// isBlockMergePath 判断路径是否支持按块合并，目前仅支持 .sy 文档。
func isBlockMergePath(path string) bool {
	return strings.HasSuffix(path, ".sy")
}

// blockMergedDecision 返回已按块合并文档的同步决策：合并结果作为本地版本发布，未采用的版本照常进入同步历史，
// 仅在合并有损时报告冲突。当前本地版本或云端版本不是合并时的版本则返回 false，按整文件策略处理。
func (mr *MergeResult) blockMergedDecision(versions *syncFileVersions) (ret syncFileDecision, ok bool) {
	merge := mr.blockMerges[versions.Path]
	if nil == merge || nil == versions.Local || nil == versions.Cloud ||
		merge.Merged.ID != versions.Local.ID || merge.Cloud.ID != versions.Cloud.ID {
		return
	}

	ret = syncFileDecision{Winner: syncFileWinnerLocal, HistoryFile: merge.Cloud, PublishLocal: true}
	if syncFileWinnerCloud == merge.Winner {
		ret.HistoryFile = merge.Local
	}
	// 数据目录中的文档内容已变更，需要通知调用方重新加载
	mr.Upserts = append(mr.Upserts, merge.Merged)
	if merge.Lossy {
		detail := &ConflictDetail{
			Path:   versions.Path,
			Type:   ConflictTypeLocalUpsertCloudUpsert,
			Base:   merge.Base,
			Local:  merge.Local,
			Cloud:  merge.Cloud,
			Winner: conflictSide(merge.Winner),
		}
		mr.ConflictDetails = append(mr.ConflictDetails, detail)
		mr.Conflicts = append(mr.Conflicts, detail.CopyFile())
		logging.LogInfof("sync merge conflict [path=%s, type=%s, winner=%s, block merged]", detail.Path, detail.Type, detail.Winner)
	} else {
		logging.LogInfof("sync block merged [path=%s]", versions.Path)
	}
	return ret, true
}

// blockMergeConflicts 对本地和云端都修改过的文档按块合并。
//
// 合并结果只写入数据目录，然后通过正常的索引流程入库，不手工构造索引条目。返回非 nil 索引时调用方需要基于该索引
// 重新计算同步合并，merges 中是已确认入库的合并结果。任何一步失败的文档保持整文件冲突策略不变。
//
// 写入数据目录后进程中断或索引失败时，合并结果只是一次普通的本地修改：合并前的本地版本仍在本地快照中，
// 云端版本仍在云端，上次同步点未变，下次同步会再次识别为冲突并重新处理。
func (repo *Repo) blockMergeConflicts(mergeResult *MergeResult, context map[string]interface{}) (ret *entity.Index, merges map[string]*syncBlockMerge, err error) {
	if nil != mergeResult.blockMerges || repo.usesAssetDownloads() {
		// 每次同步只合并一轮；按需下载模式保持现有行为
		return
	}

	type pending struct {
		merge *syncBlockMerge
		data  []byte
	}
	var pendings []*pending
	for _, detail := range mergeResult.ConflictDetails {
		if ConflictTypeLocalUpsertCloudUpsert != detail.Type || !isBlockMergePath(detail.Path) ||
			nil == detail.Base || nil == detail.Local || nil == detail.Cloud {
			continue
		}

		merge := &syncBlockMerge{Base: detail.Base, Local: detail.Local, Cloud: detail.Cloud, Winner: syncFileWinnerLocal}
		first, second := detail.Local, detail.Cloud
		if ConflictSideCloud == detail.Winner {
			merge.Winner = syncFileWinnerCloud
			first, second = second, first
		}
		baseData, openErr := repo.openFile(detail.Base)
		if nil != openErr {
			logging.LogWarnf("block merge [%s] skipped, read base failed: %s", detail.Path, openErr)
			continue
		}
		firstData, openErr := repo.openFile(first)
		if nil != openErr {
			logging.LogWarnf("block merge [%s] skipped, read winner failed: %s", detail.Path, openErr)
			continue
		}
		secondData, openErr := repo.openFile(second)
		if nil != openErr {
			logging.LogWarnf("block merge [%s] skipped, read other failed: %s", detail.Path, openErr)
			continue
		}

		merged, lossy, ok := symerge.Merge(baseData, firstData, secondData)
		if !ok || bytes.Equal(merged, firstData) {
			// 无法按块合并，或者合并结果就是被采用的版本
			continue
		}
		merge.Lossy = lossy
		pendings = append(pendings, &pending{merge: merge, data: merged})
	}
	if 1 > len(pendings) {
		return
	}

	if err = repo.prepareCheckout(); nil != err {
		return
	}
	var written []*pending
	for _, p := range pendings {
		if writeErr := repo.writeBlockMerge(p.merge, p.data); nil != writeErr {
			logging.LogWarnf("block merge [%s] skipped, write failed: %s", p.merge.Local.Path, writeErr)
			continue
		}
		written = append(written, p)
	}
	if 1 > len(written) {
		return
	}

	ret, err = func() (*entity.Index, error) {
		applied := repo.checkoutHooks.Applied
		repo.checkoutHooks.Applied = nil
		defer func() { repo.checkoutHooks.Applied = applied }()
		return repo.index("[Sync] Block merge before applying changes", false, context)
	}()
	if nil != err {
		logging.LogErrorf("index block merge failed: %s", err)
		return
	}
	files, err := repo.getFiles(ret.Files)
	if nil != err {
		logging.LogErrorf("get block merge files failed: %s", err)
		return
	}

	// 只确认索引中的内容与合并结果一致的文档，其余的按整文件策略处理
	merges = map[string]*syncBlockMerge{}
	indexed := filesByPath(files)
	for _, p := range written {
		file := indexed[p.merge.Local.Path]
		if nil == file || file.ID == p.merge.Local.ID {
			continue
		}
		data, openErr := repo.openFile(file)
		if nil != openErr || !bytes.Equal(data, p.data) {
			continue
		}
		p.merge.Merged = file
		merges[file.Path] = p.merge
	}
	return
}

// writeBlockMerge 将合并结果写入数据目录。数据目录中的文件不是合并时的本地版本则不写入。
func (repo *Repo) writeBlockMerge(merge *syncBlockMerge, data []byte) (err error) {
	relPath := merge.Local.Path
	if err = repo.rejectWorkspaceLink(relPath); nil != err {
		return
	}
	absPath := repo.absPath(relPath)
	f, err := os.CreateTemp(filepath.Dir(absPath), ".siyuan-checkout-"+util.Hash([]byte(relPath))+"-*.tmp")
	if nil != err {
		return
	}
	defer func() {
		f.Close()
		os.Remove(f.Name())
	}()
	if _, err = f.Write(data); nil != err {
		return
	}
	if err = f.Sync(); nil != err {
		return
	}
	if err = f.Close(); nil != err {
		return
	}

	filelock.Lock(absPath)
	defer filelock.Unlock(absPath)
	if err = repo.checkAssetBefore(relPath, merge.Local); nil != err {
		return
	}
	if err = repo.checkoutCanceled(); nil != err {
		return
	}
	if err = os.Rename(f.Name(), absPath); nil != err {
		return
	}
	MarkFileChanged(absPath)

	// 合并结果的时间晚于两侧版本，使其按现有规则作为较新的本地版本发布
	updated := max(time.Now().UnixMilli(), merge.Local.Updated+1000, merge.Cloud.Updated+1000)
	if chtimesErr := os.Chtimes(absPath, time.UnixMilli(updated), time.UnixMilli(updated)); nil != chtimesErr {
		logging.LogWarnf("change [%s] time failed: %s", absPath, chtimesErr)
	}
	return
}
