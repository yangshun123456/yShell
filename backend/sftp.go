package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/pkg/sftp"
)

const textFileLimit = 1024 * 1024

type activeTransfer struct {
	id         string
	sessionID  string
	isDownload bool
	cancel     context.CancelFunc
	done       chan struct{}
}

type SFTPManager struct {
	sshMgr   *SSHManager
	emitFn   func(SSHEvent)
	confirm  func(title, detail, confirmLabel string) bool
	pickSave func(defaultName string) (string, bool)

	mu            sync.Mutex
	transfers     map[string]*activeTransfer
	downloads     map[string]DownloadRecord
	downloadOrder []string
	textSaves     map[string]struct{}
}

func NewSFTPManager(
	sshMgr *SSHManager,
	emitFn func(SSHEvent),
	confirm func(title, detail, confirmLabel string) bool,
	pickSave func(defaultName string) (string, bool),
) *SFTPManager {
	return &SFTPManager{
		sshMgr:    sshMgr,
		emitFn:    emitFn,
		confirm:   confirm,
		pickSave:  pickSave,
		transfers: make(map[string]*activeTransfer),
		downloads: make(map[string]DownloadRecord),
		textSaves: make(map[string]struct{}),
	}
}

func (m *SFTPManager) emit(sessionID, kind string, data any) {
	if m.emitFn != nil {
		m.emitFn(SSHEvent{ID: sessionID, Kind: kind, Data: data})
	}
}

func (m *SFTPManager) updateDownload(rec DownloadRecord) {
	m.mu.Lock()
	if _, exists := m.downloads[rec.ID]; !exists {
		m.downloadOrder = append(m.downloadOrder, rec.ID)
	}
	m.downloads[rec.ID] = rec
	m.mu.Unlock()
	m.emit("", "download", rec)
}

func (m *SFTPManager) Downloads() []DownloadRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]DownloadRecord, 0, len(m.downloadOrder))
	for i := len(m.downloadOrder) - 1; i >= 0; i-- {
		if rec, ok := m.downloads[m.downloadOrder[i]]; ok {
			out = append(out, rec)
		}
	}
	return out
}

func (m *SFTPManager) RevealDownload(id string) error {
	m.mu.Lock()
	rec, ok := m.downloads[id]
	m.mu.Unlock()
	if !ok || rec.Status != "completed" {
		return errors.New("下载文件已移动或删除")
	}
	if _, err := os.Stat(rec.Path); err != nil {
		return errors.New("下载文件已移动或删除")
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", "-R", rec.Path).Start()
	case "windows":
		return exec.Command("explorer", "/select,"+rec.Path).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(rec.Path)).Start()
	}
}

func (m *SFTPManager) Cancel(id string) {
	m.mu.Lock()
	t := m.transfers[id]
	m.mu.Unlock()
	if t != nil {
		t.cancel()
	}
}

func (m *SFTPManager) CancelAllDownloads() {
	m.mu.Lock()
	var list []*activeTransfer
	for _, t := range m.transfers {
		if t.isDownload {
			list = append(list, t)
		}
	}
	m.mu.Unlock()
	for _, t := range list {
		t.cancel()
	}
	for _, t := range list {
		<-t.done
	}
}

func (m *SFTPManager) List(sessionID, dir string) ([]FileEntry, error) {
	s, err := m.sshMgr.Get(sessionID)
	if err != nil {
		return nil, err
	}
	abs, err := absoluteRemotePath(dir)
	if err != nil {
		return nil, err
	}
	infos, err := s.SFTP.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	entries := make([]FileEntry, 0, len(infos))
	for _, info := range infos {
		entries = append(entries, FileEntry{
			Name: info.Name(),
			Dir:  info.IsDir(),
			Size: info.Size(),
		})
	}
	return entries, nil
}

func (m *SFTPManager) remoteExists(s *SSHSession, remotePath string) (bool, error) {
	_, err := s.SFTP.Lstat(remotePath)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) || isSFTPNotFound(err) {
		return false, nil
	}
	return false, err
}

func isSFTPNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if statusErr, ok := err.(*sftp.StatusError); ok && statusErr.Code == 2 {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such file") || strings.Contains(msg, "not exist")
}

func (m *SFTPManager) ensureRemoteDirectory(s *SSHSession, dir string) error {
	_, err := m.sshMgr.Exec(s, "mkdir -p -- "+shellQuote(dir), execOptions{})
	return err
}

func (m *SFTPManager) checkRemoteDirectory(s *SSHSession, dir string, canCreate bool) error {
	clean := strings.TrimRight(dir, "/")
	if clean == "" {
		clean = "/"
	}
	findParent := ""
	if canCreate {
		findParent = `while [ ! -e "$p" ] && [ ! -L "$p" ] && [ "$p" != / ]; do p=${p%/*}; p=${p:-/}; done; `
	}
	cmd := "p=" + shellQuote(clean) + "; " + findParent +
		`test -d "$p" && test -w "$p" && test -x "$p" || { printf "目标目录无法使用或创建：%s\n" "$p" >&2; exit 1; }`
	_, err := m.sshMgr.Exec(s, cmd, execOptions{})
	return err
}

func (m *SFTPManager) uploadTarget(s *SSHSession, dest string) (os.FileInfo, error) {
	info, err := s.SFTP.Lstat(dest)
	if err != nil {
		if isSFTPNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("上传目标已存在，且不是普通文件 " + dest)
	}
	return info, nil
}

func fileMetaSignature(info os.FileInfo) string {
	if info == nil {
		return ""
	}
	var uid, gid uint32
	if st, ok := info.Sys().(*sftp.FileStat); ok && st != nil {
		uid = st.UID
		gid = st.GID
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d", info.Size(), info.ModTime().UnixNano(), uid, gid, info.Mode())
}

func sftpRenameReplace(client *sftp.Client, oldPath, newPath string) error {
	if err := client.PosixRename(oldPath, newPath); err == nil {
		return nil
	}
	_ = client.Remove(newPath)
	return client.Rename(oldPath, newPath)
}

type transferMeta struct {
	ctx        context.Context
	onProgress func(bytes, size int64)
	jobID      string
	stepIndex  *int
	nodeID     string
}

func (m *SFTPManager) Transfer(s *SSHSession, source, dest string, upload bool, meta *transferMeta) error {
	var original os.FileInfo
	if upload {
		var err error
		original, err = m.uploadTarget(s, dest)
		if err != nil {
			return err
		}
		if original != nil {
			detail := s.Server.Name + "\n" + dest
			if m.confirm == nil || !m.confirm("目标文件已存在，是否覆盖？", detail, "覆盖上传") {
				return errors.New("已取消覆盖上传")
			}
		}
	}

	id := uuid.NewString()
	baseCtx := context.Background()
	if meta != nil && meta.ctx != nil {
		baseCtx = meta.ctx
	}
	ctx, cancel := context.WithCancel(baseCtx)
	doneCh := make(chan struct{})

	m.mu.Lock()
	m.transfers[id] = &activeTransfer{
		id:         id,
		sessionID:  s.ID,
		isDownload: !upload,
		cancel:     cancel,
		done:       doneCh,
	}
	m.mu.Unlock()

	nowMs := time.Now().UnixMilli()
	var dlRec *DownloadRecord
	var upRec *TransferRecord
	if !upload {
		dlRec = &DownloadRecord{
			ID:         id,
			Path:       dest,
			LocalPath:  dest,
			RemotePath: source,
			Name:       filepath.Base(dest),
			ServerName: s.Server.Name,
			ServerID:   s.Server.ID,
			Status:     "running",
			Time:       nowMs,
		}
	} else {
		upRec = &TransferRecord{
			ID:         id,
			Name:       filepath.Base(source),
			LocalPath:  source,
			RemotePath: dest,
			ServerName: s.Server.Name,
			ServerID:   s.Server.ID,
			Status:     "running",
			Time:       nowMs,
		}
		if meta != nil {
			upRec.JobID = meta.jobID
			upRec.StepIndex = meta.stepIndex
			upRec.NodeID = meta.nodeID
		}
	}

	var size, transferred int64
	emitProgress := func() {
		if dlRec != nil {
			dlRec.Bytes = transferred
			dlRec.Size = size
			m.updateDownload(*dlRec)
		} else if upRec != nil {
			upRec.Bytes = transferred
			upRec.Size = size
			m.emit(s.ID, "transfer", *upRec)
			if meta != nil && meta.onProgress != nil {
				meta.onProgress(transferred, size)
			}
		}
	}

	outputPath := filepath.Join(filepath.Dir(dest), ".ssh-"+id+".part")
	if upload {
		if original != nil {
			outputPath = path.Join(path.Dir(dest), ".ssh-"+id+".part")
		} else {
			outputPath = dest
		}
	}
	created := false

	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.transfers, id)
		m.mu.Unlock()
		close(doneCh)
		m.emit(s.ID, "transfer-end", id)
	}()

	emitProgress()
	if !upload {
		m.emit(s.ID, "download-start", nil)
	}

	cleanupOnError := func(err error) error {
		if !upload {
			_ = os.Remove(outputPath)
			dlRec.Bytes = transferred
			dlRec.Size = size
			if ctx.Err() != nil {
				dlRec.Status = "canceled"
				dlRec.Error = ""
			} else {
				dlRec.Status = "failed"
				dlRec.Error = err.Error()
			}
			m.updateDownload(*dlRec)
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if created {
			_ = s.SFTP.Remove(outputPath)
		}
		upRec.Bytes = transferred
		upRec.Size = size
		if ctx.Err() != nil {
			upRec.Status = "canceled"
			upRec.Error = ""
		} else {
			upRec.Status = "failed"
			upRec.Error = err.Error()
		}
		m.emit(s.ID, "transfer-done", *upRec)
		return err
	}

	if upload {
		info, err := os.Stat(source)
		if err != nil || info.IsDir() {
			return cleanupOnError(errors.New("请选择本地文件上传"))
		}
		size = info.Size()
		if err := m.ensureRemoteDirectory(s, path.Dir(dest)); err != nil {
			return cleanupOnError(err)
		}
	} else {
		info, err := s.SFTP.Stat(source)
		if err != nil {
			return cleanupOnError(err)
		}
		size = info.Size()
	}

	if err := ctx.Err(); err != nil {
		return cleanupOnError(err)
	}
	emitProgress()

	var reader io.ReadCloser
	var writer io.WriteCloser
	var err error
	if upload {
		reader, err = os.Open(source)
		if err != nil {
			return cleanupOnError(err)
		}
		defer reader.Close()

		wf, werr := s.SFTP.OpenFile(outputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if werr != nil {
			return cleanupOnError(werr)
		}
		created = true
		if original != nil {
			_ = s.SFTP.Chmod(outputPath, 0o600)
		}
		writer = wf
	} else {
		reader, err = s.SFTP.Open(source)
		if err != nil {
			return cleanupOnError(err)
		}
		defer reader.Close()

		lf, werr := os.OpenFile(outputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if werr != nil {
			return cleanupOnError(werr)
		}
		created = true
		writer = lf
	}

	buf := make([]byte, 64*1024)
	lastProgress := time.Now()
	for {
		if ctx.Err() != nil {
			_ = writer.Close()
			return cleanupOnError(errors.New("传输已取消"))
		}
		n, rerr := reader.Read(buf)
		if n > 0 {
			written := 0
			for written < n {
				w, werr := writer.Write(buf[written:n])
				if werr != nil {
					_ = writer.Close()
					return cleanupOnError(werr)
				}
				written += w
			}
			transferred += int64(n)
			if time.Since(lastProgress) >= 150*time.Millisecond {
				emitProgress()
				lastProgress = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = writer.Close()
			return cleanupOnError(rerr)
		}
	}
	if err := writer.Close(); err != nil {
		return cleanupOnError(err)
	}

	if ctx.Err() != nil {
		return cleanupOnError(errors.New("传输已取消"))
	}

	if !upload {
		if err := os.Rename(outputPath, dest); err != nil {
			return cleanupOnError(err)
		}
		dlRec.Bytes = transferred
		dlRec.Size = size
		dlRec.Status = "completed"
		m.updateDownload(*dlRec)
		return nil
	}

	if original != nil {
		latest, err := m.uploadTarget(s, dest)
		if err != nil || latest == nil || fileMetaSignature(latest) != fileMetaSignature(original) {
			return cleanupOnError(errors.New("目标文件已变化，请重新确认覆盖"))
		}
		_ = s.SFTP.Chmod(outputPath, original.Mode().Perm())
		if ctx.Err() != nil {
			return cleanupOnError(errors.New("传输已取消"))
		}
		if err := sftpRenameReplace(s.SFTP, outputPath, dest); err != nil {
			return cleanupOnError(err)
		}
	}
	emitProgress()
	upRec.Bytes = transferred
	upRec.Size = size
	upRec.Status = "completed"
	m.emit(s.ID, "transfer-done", *upRec)
	return nil
}

type decodedTextFile struct {
	text    string
	bom     bool
	newline string
	version string
	attrs   os.FileInfo
}

func readRemoteTextFile(client *sftp.Client, filename string) (*decodedTextFile, error) {
	attrs, err := client.Lstat(filename)
	if err != nil {
		return nil, err
	}
	if attrs.IsDir() || !attrs.Mode().IsRegular() {
		return nil, errors.New("只能打开普通文本文件")
	}
	if attrs.Size() > textFileLimit {
		return nil, errors.New("文本编辑最多支持 1 MB")
	}
	f, err := client.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, textFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > textFileLimit {
		return nil, errors.New("文本编辑最多支持 1 MB")
	}
	if !utf8.Valid(raw) {
		return nil, errors.New("仅支持 UTF-8 文本文件")
	}
	text := string(raw)
	bom := strings.HasPrefix(text, "\uFEFF")
	if bom {
		text = strings.TrimPrefix(text, "\uFEFF")
	}
	for _, r := range text {
		if (r >= 0x00 && r <= 0x08) || r == 0x0b || r == 0x0c || (r >= 0x0e && r <= 0x1f) {
			return nil, errors.New("无法编辑二进制文件")
		}
	}

	hasCRLF := strings.Contains(text, "\r\n")
	stripped := strings.ReplaceAll(text, "\r\n", "")
	hasCR := strings.Contains(stripped, "\r")
	hasLF := strings.Contains(stripped, "\n")
	endingCount := 0
	newline := "\n"
	if hasCRLF {
		endingCount++
		newline = "\r\n"
	}
	if hasCR {
		endingCount++
		newline = "\r"
	}
	if hasLF {
		endingCount++
		newline = "\n"
	}
	if endingCount > 1 {
		return nil, errors.New("文件使用混合换行符，无法安全编辑")
	}

	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	sum := sha256.Sum256(raw)
	return &decodedTextFile{
		text:    normalized,
		bom:     bom,
		newline: newline,
		version: hex.EncodeToString(sum[:]),
		attrs:   attrs,
	}, nil
}

func saveRemoteTextFile(client *sftp.Client, filename, text, version string) (SaveTextResult, error) {
	if len(text) > textFileLimit {
		return SaveTextResult{}, errors.New("文本编辑最多支持 1 MB")
	}
	original, err := readRemoteTextFile(client, filename)
	if err != nil {
		return SaveTextResult{}, err
	}
	if original.version != version {
		return SaveTextResult{}, errors.New("远程文件已更改，请重新读取后再保存")
	}

	applyFormat := func(src string) []byte {
		body := strings.ReplaceAll(src, "\n", original.newline)
		if original.bom {
			return []byte("\uFEFF" + body)
		}
		return []byte(body)
	}

	newBytes := applyFormat(text)
	if len(newBytes) > textFileLimit {
		return SaveTextResult{}, errors.New("文本编辑最多支持 1 MB")
	}

	tmpPath := path.Join(path.Dir(filename), ".workbench-"+uuid.NewString()+".tmp")
	f, err := client.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return SaveTextResult{}, err
	}
	_ = client.Chmod(tmpPath, 0o600)

	cleanup := true
	defer func() {
		if cleanup {
			_ = client.Remove(tmpPath)
		}
	}()

	if len(newBytes) > 0 {
		if _, err := io.Copy(f, bytes.NewReader(newBytes)); err != nil {
			_ = f.Close()
			return SaveTextResult{}, err
		}
	}
	if st, ok := original.attrs.Sys().(*sftp.FileStat); ok && st != nil {
		if tmpInfo, statErr := f.Stat(); statErr == nil {
			if tmpSt, ok2 := tmpInfo.Sys().(*sftp.FileStat); ok2 && (tmpSt.UID != st.UID || tmpSt.GID != st.GID) {
				_ = client.Chown(tmpPath, int(st.UID), int(st.GID))
			}
		}
	}
	_ = f.Close()
	_ = client.Chmod(tmpPath, original.attrs.Mode().Perm())

	latest, err := readRemoteTextFile(client, filename)
	if err != nil {
		return SaveTextResult{}, err
	}
	if latest.version != version || fileMetaSignature(latest.attrs) != fileMetaSignature(original.attrs) {
		return SaveTextResult{}, errors.New("远程文件已更改，请重新读取后再保存")
	}

	backupPath := fmt.Sprintf("%s.workbench-backup-%d-%s", filename, time.Now().UnixMilli(), uuid.NewString())
	prevBytes := applyFormat(original.text)
	bf, err := client.OpenFile(backupPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return SaveTextResult{}, err
	}
	_ = client.Chmod(backupPath, 0o600)
	if len(prevBytes) > 0 {
		if _, err := io.Copy(bf, bytes.NewReader(prevBytes)); err != nil {
			_ = bf.Close()
			return SaveTextResult{}, err
		}
	}
	if err := bf.Close(); err != nil {
		return SaveTextResult{}, err
	}

	if err := sftpRenameReplace(client, tmpPath, filename); err != nil {
		return SaveTextResult{}, err
	}
	cleanup = false

	sum := sha256.Sum256(newBytes)
	return SaveTextResult{
		Version: hex.EncodeToString(sum[:]),
		Backup:  backupPath,
	}, nil
}

var permDeniedRe = regexp.MustCompile(`(?i)permission denied|operation not permitted|read-only file system`)

func (m *SFTPManager) deleteRemoteEntry(client *sftp.Client, filename string, onDeleted func(string), known os.FileInfo) error {
	attrs := known
	if attrs == nil {
		var err error
		attrs, err = client.Lstat(filename)
		if err != nil {
			return fmt.Errorf("%s: %w", filename, err)
		}
	}
	if !attrs.IsDir() {
		if err := client.Remove(filename); err != nil {
			return fmt.Errorf("%s: %w", filename, err)
		}
		onDeleted(filename)
		return nil
	}

	entries, err := client.ReadDir(filename)
	if err != nil {
		return fmt.Errorf("%s: %w", filename, err)
	}
	var files []string
	type dirEntry struct {
		path  string
		attrs os.FileInfo
	}
	var dirs []dirEntry
	for _, entry := range entries {
		name := entry.Name()
		if name == "." || name == ".." {
			continue
		}
		if name == "" || strings.Contains(name, "/") || strings.ContainsRune(name, 0) {
			return fmt.Errorf("%s: 服务器返回了无效的文件名", filename)
		}
		childPath := path.Join(filename, name)
		if entry.IsDir() {
			dirs = append(dirs, dirEntry{path: childPath, attrs: entry})
		} else {
			files = append(files, childPath)
		}
	}

	if len(files) > 0 {
		workers := 16
		if len(files) < workers {
			workers = len(files)
		}
		fileCh := make(chan string, len(files))
		for _, f := range files {
			fileCh <- f
		}
		close(fileCh)

		var errOnce sync.Once
		var firstErr error
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for f := range fileCh {
					if uerr := client.Remove(f); uerr != nil {
						errOnce.Do(func() { firstErr = fmt.Errorf("%s: %w", f, uerr) })
						return
					}
					onDeleted(f)
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return firstErr
		}
	}

	for _, d := range dirs {
		if derr := m.deleteRemoteEntry(client, d.path, onDeleted, d.attrs); derr != nil {
			return derr
		}
	}
	if err := client.RemoveDirectory(filename); err != nil {
		return fmt.Errorf("%s: %w", filename, err)
	}
	onDeleted(filename)
	return nil
}

func (m *SFTPManager) deleteRemoteFast(s *SSHSession, target string, onDeleted func(string)) error {
	attrs, err := s.SFTP.Lstat(target)
	if err != nil {
		return fmt.Errorf("%s: %w", target, err)
	}
	if !attrs.IsDir() {
		if err := s.SFTP.Remove(target); err != nil {
			return fmt.Errorf("%s: %w", target, err)
		}
		onDeleted(target)
		return nil
	}

	if _, err := m.sshMgr.Exec(s, "rm -rf -- "+shellQuote(target), execOptions{}); err == nil {
		onDeleted(target)
		return nil
	} else if permDeniedRe.MatchString(err.Error()) {
		return fmt.Errorf("%s: %w", target, err)
	} else if exists, exErr := m.remoteExists(s, target); exErr == nil && !exists {
		onDeleted(target)
		return nil
	}

	return m.deleteRemoteEntry(s.SFTP, target, onDeleted, attrs)
}

func (m *SFTPManager) File(sessionID, action, src string, dest any) (any, error) {
	s, err := m.sshMgr.Get(sessionID)
	if err != nil {
		return nil, err
	}

	destStr := ""
	if str, ok := dest.(string); ok {
		destStr = str
	}

	if action == "upload" {
		absDest, err := absoluteRemotePath(destStr)
		if err != nil {
			return nil, err
		}
		return nil, m.Transfer(s, src, absDest, true, nil)
	}

	absSrc, err := absoluteRemotePath(src)
	if err != nil {
		return nil, err
	}

	switch action {
	case "readText":
		res, err := readRemoteTextFile(s.SFTP, absSrc)
		if err != nil {
			return nil, err
		}
		return ReadTextResult{Text: res.text, Version: res.version}, nil
	case "backups":
		prefix := path.Base(absSrc) + ".workbench-backup-"
		dir := path.Dir(absSrc)
		entries, err := s.SFTP.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		var out []BackupEntry
		for _, f := range entries {
			if !f.IsDir() && strings.HasPrefix(f.Name(), prefix) {
				out = append(out, BackupEntry{
					Path: path.Join(dir, f.Name()),
					Name: f.Name(),
				})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
		if out == nil {
			out = []BackupEntry{}
		}
		return out, nil
	case "restoreText":
		rawBytes, _ := json.Marshal(dest)
		var payload struct {
			Backup  string `json:"backup"`
			Version string `json:"version"`
		}
		_ = json.Unmarshal(rawBytes, &payload)
		if payload.Backup == "" || path.Dir(payload.Backup) != path.Dir(absSrc) || !strings.HasPrefix(path.Base(payload.Backup), path.Base(absSrc)+".workbench-backup-") {
			return nil, errors.New("无效备份")
		}
		backup, err := readRemoteTextFile(s.SFTP, payload.Backup)
		if err != nil {
			return nil, err
		}
		return m.saveTextWithLock(s, absSrc, backup.text, payload.Version)
	case "saveText":
		rawBytes, _ := json.Marshal(dest)
		var payload struct {
			Text    string `json:"text"`
			Version string `json:"version"`
		}
		_ = json.Unmarshal(rawBytes, &payload)
		return m.saveTextWithLock(s, absSrc, payload.Text, payload.Version)
	case "create":
		f, err := s.SFTP.OpenFile(absSrc, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			return nil, err
		}
		return nil, f.Close()
	case "download":
		if m.pickSave == nil {
			return CancelResult{Canceled: true}, nil
		}
		savePath, ok := m.pickSave(path.Base(absSrc))
		if !ok || savePath == "" {
			return CancelResult{Canceled: true}, nil
		}
		if err := m.Transfer(s, absSrc, savePath, false, nil); err != nil {
			return nil, err
		}
		return CancelResult{Canceled: false}, nil
	case "mkdir":
		return nil, s.SFTP.Mkdir(absSrc)
	case "rename", "move":
		absDest, err := absoluteRemotePath(destStr)
		if err != nil {
			return nil, err
		}
		exists, err := m.remoteExists(s, absDest)
		if err != nil {
			return nil, err
		}
		if exists {
			return nil, errors.New("目标文件已存在")
		}
		return nil, s.SFTP.Rename(absSrc, absDest)
	case "delete":
		target := strings.TrimRight(absSrc, "/")
		if target == "" {
			return nil, errors.New("无法删除服务器根目录")
		}
		var countMu sync.Mutex
		count := 0
		lastPath := target
		lastUpdate := time.Time{}
		report := func() {
			countMu.Lock()
			c, lp := count, lastPath
			countMu.Unlock()
			m.emit(s.ID, "delete-progress", map[string]any{
				"operation": destStr,
				"target":    target,
				"count":     c,
				"path":      lp,
			})
		}
		err := m.deleteRemoteFast(s, target, func(filename string) {
			countMu.Lock()
			count++
			lastPath = filename
			now := time.Now()
			shouldEmit := now.Sub(lastUpdate) >= 120*time.Millisecond
			if shouldEmit {
				lastUpdate = now
			}
			countMu.Unlock()
			if shouldEmit {
				report()
			}
		})
		report()
		return nil, err
	default:
		return nil, errors.New("未知操作")
	}
}

func (m *SFTPManager) saveTextWithLock(s *SSHSession, absPath, text, version string) (SaveTextResult, error) {
	lockKey := fmt.Sprintf("%s:%d:%s", s.Server.Host, s.Server.Port, path.Clean(absPath))
	m.mu.Lock()
	if _, busy := m.textSaves[lockKey]; busy {
		m.mu.Unlock()
		return SaveTextResult{}, errors.New("该文件正在保存，请稍后重试")
	}
	m.textSaves[lockKey] = struct{}{}
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		delete(m.textSaves, lockKey)
		m.mu.Unlock()
	}()

	return saveRemoteTextFile(s.SFTP, absPath, text, version)
}
